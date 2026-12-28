{ pkgs, ... }:

let
  tools = pkgs.callPackage ../../../tools/package.nix { };
in
{
  users.groups.link-probe = { };
  users.users.link-probe = {
    isSystemUser = true;
    group = "link-probe";
  };

  systemd.services.link-probe = {
    description = "ARP probe of the Keenetic link";
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "simple";
      User = "link-probe";
      Group = "link-probe";
      ExecStart = "${tools.linkprobe}/bin/linkprobe -interface eno1 -target 192.168.2.2";
      Restart = "always";
      RestartSec = "5";
      NoNewPrivileges = true;
      ProtectHome = true;
      ProtectSystem = "strict";
      PrivateTmp = true;
      AmbientCapabilities = [ "CAP_NET_RAW" ];
      CapabilityBoundingSet = [ "CAP_NET_RAW" ];
      RestrictAddressFamilies = [ "AF_PACKET" "AF_INET" "AF_INET6" "AF_NETLINK" ];
    };
  };
}
