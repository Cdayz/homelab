{ lib, ... }:

let
  wan = "enp3s0"; # порт в сторону провайдера (транспорт для PPPoE)
  lan = "eno1"; # порт в сторону WAN-порта роутера
  homeLAN = "192.168.1.0/24";
  keeneticWAN = "192.168.2.2";

  # ICMP для диагностики с nucbox и из LAN. TCP и DNS только для экспортера.
  probeRules = lib.concatMap (server: map (interface: {
    IncomingInterface = interface;
    To = "${server}/32";
    IPProtocol = "icmp";
  }) [ "lo" lan ]) [ "1.1.1.1" "8.8.8.8" ] ++ [
    {
      IncomingInterface = "lo";
      User = "blackbox-exporter";
      To = "1.0.0.1/32";
      IPProtocol = "tcp";
      DestinationPort = 443;
    }
    {
      IncomingInterface = "lo";
      User = "blackbox-exporter";
      To = "77.88.8.8/32";
      IPProtocol = "udp";
      DestinationPort = 53;
    }
  ];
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
    # Обратный путь к клиентам Home при отключённом NAT Keenetic.
    routes = [
      {
        Destination = homeLAN;
        Gateway = keeneticWAN;
      }
    ];

    # После Tailscale (52xx), перед auto_route sing-box (9000+).
    routingPolicyRules = lib.imap0 (index: rule: rule // {
      Priority = 8000 + index;
      Table = 254; # main, default через ppp0
    }) probeRules;
  };

  # Оба варианта для трафика мимо TUN, включая DNS при остановке split-vpn.
  networking.nat = {
    enable = true;
    externalInterface = "ppp0";
    internalInterfaces = [ lan ];
    internalIPs = [ "192.168.2.0/24" homeLAN ];
  };

  # DNS самого бокса; форварднутый DNS домашних устройств перехватывает
  # sing-box (hijack-dns) и режет по domains.json
  networking.nameservers = [ "77.88.8.8" ];
}
