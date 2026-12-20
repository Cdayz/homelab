{
  services.openssh.openFirewall = false;

  networking.firewall = {
    enable = true;

    allowPing = true;
    logRefusedConnections = false;

    allowedTCPPorts = [ ];

    # ssh: LAN через NAT Кинетика приходит на eno1, tailnet — через trusted
    # tailscale0; ppp0 смотрит в интернет и ssh не открывает
    interfaces.eno1.allowedTCPPorts = [ 22 ];

    extraCommands = ''
      # PPPoE MTU 1492: clamp MSS форварднутого трафика (путь мимо sing-box)
      iptables -I FORWARD 1 -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
    '';

    extraStopCommands = ''
      iptables -D FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu || true
    '';
  };
}
