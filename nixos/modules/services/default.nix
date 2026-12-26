{ ... }:

{
  imports = [
    ./rex.nix
    ./ssh.nix
    ./split-vpn
    ./tailscale.nix
    ./monitoring
  ];
}
