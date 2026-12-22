{ pkgs, ... }:

{
  services.tailscale = {
    enable = true;
    openFirewall = true;
    useRoutingFeatures = "server";
  };

  # tailscaled ходит мимо tun (fwmark 0x80000), а прямой путь до части
  # Cloudflare-хостов (Let's Encrypt, часть control plane) с провайдерского
  # IP задушен DPI — заводим его HTTP(S) через локальный прокси sing-box
  # (mixed inbound 127.0.0.1:2080, outbound direct). UDP MagicSock через
  # прокси не ходит — прямые соединения не затронуты. sing-box рестартует
  # за 5с, tailscaled переподключится следом
  systemd.services.tailscaled.environment = {
    HTTPS_PROXY = "http://127.0.0.1:2080";
    HTTP_PROXY = "http://127.0.0.1:2080";
    NO_PROXY = "localhost,127.0.0.1,100.100.100.100";
  };

  # lego (ACME-клиент tailscaled) HTTPS_PROXY игнорирует — его запросы к LE
  # уходят fwmark-путём напрямую и виснут на задушенном Cloudflare.
  # Правило 5200 (раньше tailscale-правил 5210) отправляет ВЕСЬ fwmark-нутый
  # трафик tailscaled в tun sing-box'а, где он разбирается сплитом как
  # обычный: control/DERP/LE → direct, доезжает. Таблица 2022 есть только
  # при живом sing-box; без него lookup пустой и трафик идёт напрямую
  systemd.services.tailscale-acme-route = {
    description = "Route tailscaled traffic through sing-box tun";
    before = [ "network.target" ];
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = [
        "${pkgs.iproute2}/bin/ip rule add from all fwmark 0x80000/0xff0000 lookup 2022 priority 5200"
      ];
      ExecStop = [
        "-${pkgs.iproute2}/bin/ip rule del from all fwmark 0x80000/0xff0000 lookup 2022 priority 5200"
      ];
    };
  };

  # exit node не объявляем: нода и так шлюз домашнего vpn; флаг живёт в
  # state tailscaled и переживает ребуты — enforcing держит его выключенным
  systemd.services.tailscale-no-exit-node = {
    description = "Ensure nucbox does not advertise exit node";
    after = [ "tailscaled.service" ];
    wants = [ "tailscaled.service" ];
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "oneshot";
      Restart = "on-failure";
      RestartSec = "10s";
      ExecStartPre = "-${pkgs.coreutils}/bin/sleep 3";
    };
    script = ''
      exec ${pkgs.tailscale}/bin/tailscale set --advertise-exit-node=false
    '';
  };

  # GRO на lan-порту: без него проседает форвардинг udp через бокс
  systemd.services.tailscale-gro-fix = {
    description = "Enable UDP GRO forwarding on eno1 (exit node throughput)";
    after = [ "systemd-networkd.service" ];
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "oneshot";
      ExecStart = [
        "${pkgs.ethtool}/bin/ethtool -K eno1 rx-udp-gro-forwarding on"
        "${pkgs.ethtool}/bin/ethtool -K eno1 rx-gro-list off"
      ];
    };
  };

  # exit node: форвард телефона через бокс (docker раньше включал это сам)
  boot.kernel.sysctl."net.ipv4.ip_forward" = 1;

  networking.firewall.trustedInterfaces = [ "tailscale0" ];
}
