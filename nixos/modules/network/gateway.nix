{ ... }:

let
  wan = "enp3s0"; # порт в сторону провайдера (транспорт для PPPoE)
  lan = "eno1"; # порт в сторону WAN-порта роутера
in
{
  # WAN: IP не нужен, линк терминирует pppd (см. pppoe.nix)
  systemd.network.networks."30-${wan}" = {
    matchConfig.Name = wan;
    networkConfig.LinkLocalAddressing = "no";
    linkConfig.RequiredForOnline = "no";
  };

  systemd.network.networks."30-${lan}" = {
    matchConfig.Name = lan;
    address = [ "192.168.2.1/24" ];
    networkConfig.LinkLocalAddressing = "no";
    linkConfig.RequiredForOnline = "routable";
  };

  # домашняя сеть за роутером (192.168.1.0/24 за NAT Кинетика) ходит через нас:
  # форварднутый TCP перехватывает sing-box (auto_redirect), остальное — прямой
  # форвард с masquerade; так сеть живёт даже если split-vpn упал
  networking.nat = {
    enable = true;
    externalInterface = "ppp0";
    internalInterfaces = [ lan ];
    internalIPs = [ "192.168.2.0/24" ];
  };

  # DNS самого бокса; форварднутый DNS домашних устройств перехватывает
  # sing-box (hijack-dns) и режет по domains.json
  networking.nameservers = [ "77.88.8.8" ];
}
