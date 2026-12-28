{
  services.openssh.openFirewall = false;

  networking.firewall = {
    enable = true;

    allowPing = true;
    logRefusedConnections = false;

    allowedTCPPorts = [ ];

    # ssh: LAN с NAT и без него приходит на eno1, tailnet — через trusted
    # tailscale0; ppp0 смотрит в интернет и ssh не открывает
    interfaces.eno1.allowedTCPPorts = [ 22 ];

    extraCommands = ''
      # Новый маршрут в Home не должен открывать входящие соединения с WAN.
      iptables -I FORWARD 1 -i ppp0 -d 192.168.1.0/24 -m conntrack ! --ctstate ESTABLISHED,RELATED -j DROP
      # PPPoE MTU 1492: clamp MSS форварднутого трафика (путь мимо sing-box)
      iptables -I FORWARD 1 -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
      # Клиентский DNS всегда на 77.88.8.8: при живом sing-box это не важно —
      # hijack-dns перехватывает запрос в tun по содержимому, а не по адресату;
      # при простое туннеля правило split-vpn-guard уводит dport 53 в main,
      # и резолв идет напрямую (второй уровень доверия по политике DNS)
      iptables -t nat -A PREROUTING -i eno1 ! -d 192.168.0.0/16 -p udp --dport 53 -j DNAT --to-destination 77.88.8.8
      iptables -t nat -A PREROUTING -i eno1 ! -d 192.168.0.0/16 -p tcp --dport 53 -j DNAT --to-destination 77.88.8.8
    '';

    extraStopCommands = ''
      iptables -D FORWARD -i ppp0 -d 192.168.1.0/24 -m conntrack ! --ctstate ESTABLISHED,RELATED -j DROP || true
      iptables -D FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu || true
      iptables -t nat -D PREROUTING -i eno1 ! -d 192.168.0.0/16 -p udp --dport 53 -j DNAT --to-destination 77.88.8.8 || true
      iptables -t nat -D PREROUTING -i eno1 ! -d 192.168.0.0/16 -p tcp --dport 53 -j DNAT --to-destination 77.88.8.8 || true
    '';
  };
}
