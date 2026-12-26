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

  # Fail-closed policy routing: forwarded traffic that no sing-box rule claimed
  # is blackholed instead of leaking out ppp0 while the tunnel is down
  # (restarts, crashes, failed config checks). The priority sits below the
  # sing-box auto_route rules (8000-9010) and above the main table (32766), so
  # while sing-box is up its 9003 rule steers LAN traffic into the tun first;
  # nucbox local traffic is iif lo and skips the rule, sing-box marks its own
  # sockets with fwmark 0x80000 (rules 5210). Escape hatch: ip rule del pref 10000.
  systemd.services.split-vpn-guard = {
    description = "Blackhole forwarded traffic that bypasses the split-vpn tun";
    after = [ "network-online.target" ];
    wantedBy = [ "multi-user.target" ];
    path = [ pkgs.iproute2 ];
    serviceConfig = commonHardening // {
      Type = "oneshot";
      RemainAfterExit = true;
      CapabilityBoundingSet = [ "CAP_NET_ADMIN" ];
    };
    script = ''
      ip rule show | grep -q "10000:" || ip rule add pref 10000 not iif lo blackhole
      ip -6 rule show | grep -q "10000:" || ip -6 rule add pref 10000 not iif lo blackhole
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
