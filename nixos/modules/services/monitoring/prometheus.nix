{ pkgs, ... }:

let
  blackboxModules = (pkgs.formats.yaml { }).generate "blackbox-modules.yaml" {
    modules = {
      icmp_wan = {
        prober = "icmp";
        timeout = "800ms";
        icmp.preferred_ip_protocol = "ip4";
      };
      http_via_tunnel = {
        prober = "http";
        timeout = "10s";
        http = { preferred_ip_protocol = "ip4"; follow_redirects = false; };
      };
      http_via_direct = {
        prober = "http";
        timeout = "10s";
        http = { preferred_ip_protocol = "ip4"; follow_redirects = false; };
      };
      tcp_internet = {
        prober = "tcp";
        timeout = "5s";
        tcp = { preferred_ip_protocol = "ip4"; };
      };
      dns_direct = {
        prober = "dns";
        timeout = "5s";
        dns = {
          query_name = "github.com";
          query_type = "A";
          preferred_ip_protocol = "ip4";
          transport_protocol = "udp";
        };
      };
    };
  };

  # gateway.nix ограничивает обход TUN протоколом, адресом и UID экспортера.
  mkProbe =
    {
      job,
      module,
      target,
      path,
      exporter ? "127.0.0.1:9115",
      interval ? "30s",
    }:
    {
      job_name = job;
      metrics_path = "/probe";
      scrape_interval = interval;
      scrape_timeout = if interval == "1s" then "950ms" else if interval == "5s" then "4500ms" else "10s";
      params = { module = [ module ]; };
      static_configs = [
        {
          targets = [ target ];
          labels = { probe_path = path; };
        }
      ];
      relabel_configs = [
        {
          source_labels = [ "__address__" ];
          target_label = "__param_target";
        }
        {
          source_labels = [ "__param_target" ];
          target_label = "instance";
        }
        {
          target_label = "__address__";
          replacement = exporter;
        }
      ];
    };
in
{
  # networkd resolves User= before the exporter starts.
  users.groups.blackbox-exporter = { };
  users.users.blackbox-exporter = {
    isSystemUser = true;
    group = "blackbox-exporter";
  };

  services.prometheus = {
    enable = true;
    listenAddress = "127.0.0.1";
    port = 9090;
    retentionTime = "30d";
    globalConfig.scrape_interval = "15s";

    exporters = {
      node = {
        enable = true;
        port = 9100;
        listenAddress = "127.0.0.1";
        enabledCollectors = [
          "systemd"
          "processes"
          "diskstats"
          "filesystem"
          "netstat"
          "qdisc"
          "netclass"
          "hwmon"
        ];
      };
      blackbox = {
        enable = true;
        port = 9115;
        listenAddress = "127.0.0.1";
        configFile = blackboxModules;
      };
      process = {
        enable = true;
        port = 9256;
        listenAddress = "127.0.0.1";
        settings = {
          process_names = [
            {
              name = "sing-box";
              comm = [ "sing-box" ];
            }
          ];
        };
      };
    };

    scrapeConfigs = [
      { job_name = "prometheus"; static_configs = [{ targets = [ "127.0.0.1:9090" ]; }]; }
      { job_name = "node"; static_configs = [{ targets = [ "127.0.0.1:9100" ]; }]; }
      { job_name = "grafana"; static_configs = [{ targets = [ "127.0.0.1:3000" ]; }]; }
      { job_name = "loki"; static_configs = [{ targets = [ "127.0.0.1:3100" ]; }]; }
      { job_name = "split-metrics"; static_configs = [{ targets = [ "127.0.0.1:9117" ]; }]; }
      { job_name = "split-autovpn"; static_configs = [{ targets = [ "127.0.0.1:9118" ]; }]; }
      { job_name = "sing-box-process"; static_configs = [{ targets = [ "127.0.0.1:9256" ]; }]; }
      { job_name = "alloy"; static_configs = [{ targets = [ "127.0.0.1:12345" ]; }]; }
      (mkProbe {
        job = "blackbox-icmp-cloudflare";
        module = "icmp_wan";
        target = "1.1.1.1";
        path = "wan";
        interval = "1s";
      })
      (mkProbe {
        job = "blackbox-icmp-google";
        module = "icmp_wan";
        target = "8.8.8.8";
        path = "wan";
        interval = "1s";
      })
      (mkProbe {
        job = "blackbox-icmp-keenetic";
        module = "icmp_wan";
        target = "192.168.2.2";
        path = "lan";
        interval = "1s";
      })
      (mkProbe {
        job = "blackbox-http-tunnel";
        module = "http_via_tunnel";
        target = "https://cache.nixos.org/nix-cache-info";
        path = "tun-vless";
        interval = "15s";
      })
      (mkProbe {
        job = "blackbox-http-direct";
        module = "http_via_direct";
        target = "https://github.com";
        path = "tun-direct";
        interval = "15s";
      })
      (mkProbe {
        job = "blackbox-tcp-wan";
        module = "tcp_internet";
        target = "1.0.0.1:443";
        interval = "5s";
        path = "wan";
      })
      (mkProbe {
        job = "blackbox-dns-direct";
        module = "dns_direct";
        target = "77.88.8.8:53";
        path = "dns-upstream";
        interval = "15s";
      })
      (mkProbe {
        job = "blackbox-dns-cold";
        module = "dns_direct";
        target = "127.0.0.1:15353";
        path = "dns-cold";
        interval = "15s";
      })
      (mkProbe {
        job = "blackbox-dns-vpn";
        module = "dns_direct";
        target = "127.0.0.1:15355";
        path = "dns-vpn";
        interval = "15s";
      })
      (mkProbe {
        job = "split-dns-warm";
        module = "dns_warm";
        target = "127.0.0.1:15354";
        exporter = "127.0.0.1:9117";
        path = "dns-warm";
        interval = "15s";
      })
      (mkProbe {
        job = "split-udp-vless";
        module = "stun_vless";
        target = "127.0.0.1:13478";
        exporter = "127.0.0.1:9117";
        path = "udp-vless";
        interval = "15s";
      })
      (mkProbe {
        job = "split-udp-game";
        module = "stun_game";
        target = "127.0.0.1:13479";
        exporter = "127.0.0.1:9117";
        path = "udp-game";
        interval = "15s";
      })
    ];
  };
}
