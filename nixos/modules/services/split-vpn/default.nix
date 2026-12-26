{ config, lib, pkgs, ... }:

let
  vlessUri = config.sops.secrets."vpn/vless-uri".path;
  clashApiSecret = config.sops.secrets."vpn/clash-api-secret".path;

  # какие домены куда: domains.json
  domainsFile = ./domains.json;

  # cronet/naive не нужны, а vendored cronet-go валит сборку 1.14 в strict-cgo
  sing-box = pkgs.sing-box.override {
    withStaticCronet = false;
    withNaiveOutbound = false;
  };

  tools = pkgs.callPackage ../../../tools/package.nix { };

  commonHardening = {
    MemoryDenyWriteExecute = true;
    NoNewPrivileges = true;
    ProtectHome = true;
    ProtectKernelModules = true;
    ProtectKernelTunables = true;
    RestrictNamespaces = true;
    RestrictRealtime = true;
    RestrictSUIDSGID = true;
    SystemCallArchitectures = "native";
    UMask = "0077";
  };
in
{
  imports = [ ./autovpn.nix ];

  services.split-autovpn = {
    enable = true;
    observe = true;
  };

  sops.secrets."vpn/vless-uri" = {
    restartUnits = [ "split-vpn.service" ];
  };
  sops.secrets."vpn/clash-api-secret" = {
    restartUnits = [
      "split-vpn.service"
      "split-autovpn.service"
    ];
  };

  # Direct UDP sockets on ppp0 overflowed at the old 208 KiB receive limit.
  # This is the default for new sockets; TCP has separate tcp_rmem settings.
  boot.kernel.sysctl."net.core.rmem_default" = 1048576;

  # Apply only to the current VLESS endpoint. Reapply on PPPoE reconnect.
  services.udev.extraRules = ''
    ACTION=="add", SUBSYSTEM=="net", KERNEL=="ppp0", TAG+="systemd", ENV{SYSTEMD_WANTS}+="split-vpn-tcp.service"
  '';
  systemd.services.split-vpn-tcp = {
    description = "Reduce TCP retransmission delay to the VLESS endpoint";
    wantedBy = [ "split-vpn.service" ];
    bindsTo = [ "sys-subsystem-net-devices-ppp0.device" ];
    partOf = [ "split-vpn.service" ];
    after = [ "sys-subsystem-net-devices-ppp0.device" "split-vpn.service" ];
    unitConfig.ConditionPathExists = "/run/split-vpn/config.json";
    path = [ pkgs.iproute2 pkgs.jq pkgs.getent ];
    serviceConfig = commonHardening // {
      Type = "oneshot";
      RemainAfterExit = true;
      RuntimeDirectory = "split-vpn-tcp";
      CapabilityBoundingSet = [ "CAP_NET_ADMIN" ];
      Restart = "on-failure";
      RestartSec = "10s";
    };
    script = ''
      server=$(jq -er '.outbounds[] | select(.tag == "via-vpn") | .server' /run/split-vpn/config.json)
      # The provider uses a hostname. Select its first IPv4 address.
      addresses=$(getent ahostsv4 "$server")
      read -r server _ <<< "$addresses"
      [[ "$server" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]] || exit 1
      ip route add "$server/32" dev ppp0 metric 177 rto_min 60ms
      echo "$server" > "$RUNTIME_DIRECTORY/server"
    '';
    preStop = ''
      if [[ -f "$RUNTIME_DIRECTORY/server" ]]; then
        read -r server < "$RUNTIME_DIRECTORY/server"
        ip route del "$server/32" dev ppp0 metric 177 || true
      fi
    '';
  };

  systemd.services.split-vpn-ruleset = {
    description = "antizapret rule-set from antifilter.download";
    after = [ "network-online.target" "split-vpn.service" ];
    wants = [ "network-online.target" ];
    wantedBy = [ "multi-user.target" ];

    path = [ pkgs.systemd ];

    serviceConfig = commonHardening // {
      Type = "oneshot";
      StateDirectory = "split-vpn";
      ProtectSystem = "strict";
      ReadWritePaths = [ "/var/lib/split-vpn" ];
      ExecStart = "${tools}/bin/ruleset /var/lib/split-vpn ${sing-box}/bin/sing-box";
    };
  };

  systemd.timers.split-vpn-ruleset = {
    description = "Daily antizapret rule-set refresh";
    timerConfig = {
      OnCalendar = "*-*-* 04:40:00";
      Persistent = true;
    };
    wantedBy = [ "timers.target" ];
  };

  # Fail-closed policy routing for tunnel downtime: forwarded LAN traffic that
  # no sing-box rule claimed is blackholed instead of leaking out ppp0 during
  # restarts, crashes and failed config checks. DNS is the carve-out: dport 53
  # falls through to main and leaves via ppp0 NAT (see the DNAT in
  # gateway.nix), so resolution survives the outage.
  # Two hard lessons from the first attempt (reverted in fba6a86):
  # - scope the rules positively with iif eno1. `not iif lo` also matched the
  #   unset-iif fib lookups the kernel runs to validate route nexthops, which
  #   broke sing-box tun setup with "add route: no route to host" for as long
  #   as the rule existed;
  # - clean the rules up on unit stop. A deleted unit leaves its kernel rules
  #   behind, so reverting the commit did not undo the blackhole and only a
  #   reboot cleared it. Rollback is now `systemctl stop split-vpn-guard`.
  # Riot Direct ranges bypass the tun at policy routing (2026-12-26): Valorant
  # UDP loses packets on the gvisor hop — during that evening the PC lost
  # probes only on flows crossing the tun (wan-cf, ntp-eu) while LAN and
  # ppp0-direct probes stayed clean, and sing-box dials intermittently failed
  # with "no route to host". These rules send the game straight out ppp0 via
  # main, the same path the WAN probes use. AWS Global Accelerator endpoints
  # (login, ping) stay in the tun: their ranges are AWS-shared and cannot be
  # bypassed by destination safely.
  # Prefs sit between the DNS carve-out (8000-8005) and the tun rules (9001+).
  systemd.services.split-vpn-guard = {
    description = "Blackhole forwarded traffic that bypasses the split-vpn tun";
    after = [ "network-online.target" ];
    wantedBy = [ "multi-user.target" ];
    path = [ pkgs.iproute2 pkgs.gnugrep ];
    serviceConfig = commonHardening // {
      Type = "oneshot";
      RemainAfterExit = true;
      CapabilityBoundingSet = [ "CAP_NET_ADMIN" ];
      ExecStopPost = [
        "${pkgs.iproute2}/bin/ip rule del pref 8100"
        "${pkgs.iproute2}/bin/ip rule del pref 8101"
        "${pkgs.iproute2}/bin/ip rule del pref 8102"
        "${pkgs.iproute2}/bin/ip rule del pref 8103"
        "${pkgs.iproute2}/bin/ip rule del pref 8104"
        "${pkgs.iproute2}/bin/ip rule del pref 9998"
        "${pkgs.iproute2}/bin/ip rule del pref 9999"
        "${pkgs.iproute2}/bin/ip rule del pref 10000"
      ];
    };
    script = ''
      ip rule show | grep -q "8100:" || ip rule add pref 8100 iif eno1 to 185.40.64.0/22 lookup main
      ip rule show | grep -q "8101:" || ip rule add pref 8101 iif eno1 to 162.249.72.0/24 lookup main
      ip rule show | grep -q "8102:" || ip rule add pref 8102 iif eno1 to 162.249.75.0/24 lookup main
      ip rule show | grep -q "8103:" || ip rule add pref 8103 iif eno1 to 43.229.65.0/24 lookup main
      ip rule show | grep -q "8104:" || ip rule add pref 8104 iif eno1 to 151.106.248.0/24 lookup main
      ip rule show | grep -q "9998:" || ip rule add pref 9998 iif eno1 ipproto tcp dport 53 lookup main
      ip rule show | grep -q "9999:" || ip rule add pref 9999 iif eno1 ipproto udp dport 53 lookup main
      ip rule show | grep -q "10000:" || ip rule add pref 10000 iif eno1 blackhole
    '';
  };

  systemd.services.split-vpn = {
    description = "Split VPN egress: openai + antizapret via vless, rest direct";
    after = [ "network-online.target" ];
    wants = [ "network-online.target" ];
    wantedBy = [ "multi-user.target" ];

    serviceConfig = commonHardening // {
      Type = "simple";
      RuntimeDirectory = "split-vpn";
      StateDirectory = "split-vpn";
      # Only a cold start without usable SRS needs a network fetch.
      TimeoutStartSec = "15min";
      ExecStartPre = [
        "${tools}/bin/ruleset --bootstrap /var/lib/split-vpn ${sing-box}/bin/sing-box"
        "${tools}/bin/make-singbox /run/split-vpn/config.json ${domainsFile} ${vlessUri} ${clashApiSecret} /var/lib/split-vpn"
        "${sing-box}/bin/sing-box check -c /run/split-vpn/config.json"
      ];
      ExecStart = "${sing-box}/bin/sing-box run -c /run/split-vpn/config.json";
      Restart = "always";
      RestartSec = "5";
      AmbientCapabilities = [
        "CAP_NET_ADMIN"
        "CAP_NET_RAW"
      ];
      CapabilityBoundingSet = [
        "CAP_NET_ADMIN"
        "CAP_NET_RAW"
      ];
      ProtectSystem = "strict";
      ReadWritePaths = [ "/var/lib/split-vpn" ];
    };
  };
}
