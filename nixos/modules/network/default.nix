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

  # sing-box, tailscaled и split-vpn-guard ставят policy rules и маршруты
  # поверх networkd. По умолчанию networkd при reload сносит «чужие» правила
  # (2026-12-27: правила tun 9000+ и guard 10000 ушли при reload, сплит стал
  # ходить мимо туннеля). tailscale официально рекомендует то же самое
  systemd.network.config.networkConfig = {
    ManageForeignRoutingPolicyRules = false;
    ManageForeignRoutes = false;
  };
}
