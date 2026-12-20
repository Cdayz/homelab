{ ... }:

{
  imports = [
    ./firewall.nix
    ./gateway.nix
    ./pppoe.nix
  ];

  networking.useDHCP = false;
  networking.useNetworkd = true;
  networking.networkmanager.enable = false;
  systemd.network.enable = true;

}
