{ pkgs, ... }:

let
  tools = pkgs.callPackage ../../../tools/package.nix { };
in
{
  systemd.services.split-vpn-metrics = {
    description = "Export split-vpn/rule-set state as prometheus metrics";
    path = [ pkgs.iproute2 ];
    wantedBy = [ "multi-user.target" ];
    # sing-box 1.14.4 bypasses its DNS cache for the OPT record sent by Go.
    environment.GODEBUG = "netedns0=0";
    serviceConfig = {
      Type = "simple";
      ExecStart = "${tools.split-metrics}/bin/split-metrics";
      Restart = "always";
      RestartSec = "5";
      NoNewPrivileges = true;
      ProtectHome = true;
      ProtectSystem = "strict";
      PrivateTmp = true;
    };
  };
}
