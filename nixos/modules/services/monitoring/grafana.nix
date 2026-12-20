{ config, pkgs, ... }:

{
  sops.secrets."monitoring/grafana-admin-password" = { };
  sops.secrets."monitoring/grafana-secret-key" = { };

  sops.templates."grafana-admin-password" = {
    content = config.sops.placeholder."monitoring/grafana-admin-password";
    owner = "grafana";
    restartUnits = [ "grafana.service" ];
  };
  sops.templates."grafana-secret-key" = {
    content = config.sops.placeholder."monitoring/grafana-secret-key";
    owner = "grafana";
    restartUnits = [ "grafana.service" ];
  };

  # доступ только с tailnet: tailscale0 в trustedInterfaces, LAN отсечён
  services.grafana = {
    enable = true;
    dataDir = "/var/lib/grafana";

    settings = {
      server = {
        # только loopback: наружу выставляет tailscale serve (см. ниже),
        # ни LAN, ни tailnet напрямую до порта не достучатся
        http_addr = "127.0.0.1";
        http_port = 3000;
        domain = "nucbox.saiga-darter.ts.net";
        root_url = "https://nucbox.saiga-darter.ts.net";
      };
      security = {
        # break-glass вход: только через ssh-туннель с самого бокса
        admin_user = "admin";
        admin_password = "$__file{/run/secrets/rendered/grafana-admin-password}";
        secret_key = "$__file{/run/secrets/rendered/grafana-secret-key}";
      };
      "auth.proxy" = {
        # с Grafana 13 auth-методы требуют явного enabled
        enabled = true;
        # tailscale serve подставляет Tailscale-User-Login для tailnet-клиентов;
        # это и есть SSO — пароля нет. serve проксирует прозрачным тупиком
        # (grafana видит реальный IP клиента из 100.64/10), поэтому whitelist —
        # весь tailnet, а не 127.0.0.1. Спуфить заголовок снаружи нельзя:
        # порт слушает loopback, serve перезаписывает клиентские Tailscale-*
        header_name = "Tailscale-User-Login";
        header_property = "username";
        auto_sign_up = true;
        whitelist = "127.0.0.1,100.64.0.0/10";
        org_mapping = "*:1:Admin";
      };
      users.allow_sign_up = false;
      analytics = {
        reporting_enabled = false;
        check_for_updates = false;
      };
    };

    provision.datasources.settings = {
      apiVersion = 1;
      datasources = [
        {
          name = "Prometheus";
          type = "prometheus";
          uid = "prometheus";
          access = "proxy";
          url = "http://127.0.0.1:9090";
          isDefault = true;
          editable = false;
          jsonData.timeInterval = "15s";
        }
        {
          name = "Loki";
          type = "loki";
          uid = "loki";
          access = "proxy";
          url = "http://127.0.0.1:3100";
          editable = false;
          jsonData.maxLines = 1000;
        }
      ];
    };

    provision.dashboards.settings.providers = [
      {
        name = "nucbox";
        type = "file";
        options.path = ./dashboards;
      }
    ];
  };

  # serve в foreground (процесс и есть прокси), TLS на ts.net-имя: сертификат
  # через ACME теперь доезжает, потому что tailscaled ходит через локальный
  # прокси sing-box (см. tailscale.nix)
  systemd.services.tailscale-serve-grafana = {
    description = "Expose grafana on the tailnet via tailscale serve";
    after = [ "tailscaled.service" "grafana.service" ];
    wants = [ "tailscaled.service" ];
    wantedBy = [ "multi-user.target" ];
    serviceConfig = {
      Type = "simple";
      Restart = "always";
      RestartSec = "10s";
      # tailscaled при общем switch рестартует рядом — даём ему подняться,
      # иначе serve падает на "unexpected state: NoState"
      ExecStartPre = "-${pkgs.coreutils}/bin/sleep 3";
    };
    script = ''
      exec ${pkgs.tailscale}/bin/tailscale serve http://127.0.0.1:3000
    '';
  };
}
