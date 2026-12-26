{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.services.split-autovpn;
  tools = pkgs.callPackage ../../../tools/package.nix { };
  domainsFile = ./domains.json;
  observeFlag = lib.boolToString cfg.observe;
in
{
  options.services.split-autovpn = {
    enable = lib.mkEnableOption "split-autovpn dynamic TSPU bypass";
    observe = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Detect stalled sites and run probes without writing routing rules.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    systemd.services.split-autovpn = {
      description = "Split VPN dynamic TSPU bypass: detect stalled direct sites, route via VLESS";
      after = [
        "network-online.target"
        "split-vpn.service"
      ];
      wants = [ "network-online.target" ];
      wantedBy = [ "multi-user.target" ];

      serviceConfig = {
        Type = "simple";
        User = "split-autovpn";
        Group = "split-autovpn";
        StateDirectory = "split-autovpn";
        RuntimeDirectory = "split-autovpn";
        ExecStart = ''
          ${tools}/bin/split-autovpn watch \
            --clash-api 127.0.0.1:9120 \
            --clash-api-secret-file ${config.sops.secrets."vpn/clash-api-secret".path} \
            --domains-file ${domainsFile} \
            --state /var/lib/split-autovpn/state.json \
            --rules-dir /var/lib/split-vpn \
            --observe=${observeFlag} \
            --metrics 127.0.0.1:9118 \
            --socket /run/split-autovpn/control.sock
        '';
        Restart = "on-failure";
        RestartSec = "10s";
        ReadWritePaths = [ "/var/lib/split-vpn" ];
        ProtectSystem = "strict";
        RestrictAddressFamilies = [
          "AF_INET"
          "AF_INET6"
          "AF_UNIX"
        ];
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
        PrivateTmp = true;
      };
    };

    users.users.split-autovpn = {
      isSystemUser = true;
      group = "split-autovpn";
    };
    users.groups.split-autovpn = { };
  };
}
