{ pkgs, ... }:

let
  tools = pkgs.callPackage ../../../tools/package.nix { };
in
{
  systemd.services.split-vpn-metrics = {
    description = "Export split-vpn/rule-set state as prometheus metrics";
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "simple";
      ExecStart = "${tools}/bin/split-metrics";
      Restart = "always";
      RestartSec = "5";
      NoNewPrivileges = true;
      ProtectHome = true;
      ProtectSystem = "strict";
      PrivateTmp = true;
    };
  };
}
