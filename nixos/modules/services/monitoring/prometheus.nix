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
        http = { preferred_ip_protocol = "ip4"; };
      };
      http_via_direct = {
        prober = "http";
        timeout = "10s";
        http = { preferred_ip_protocol = "ip4"; };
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

  # Для ICMP с самого nucbox в gateway.nix есть исключения из TUN.
  mkProbe =
    {
      job,
      module,
      target,
      path,
      extraParams ? { },
      interval ? "30s",
    }:
    {
      job_name = job;
      metrics_path = "/probe";
      scrape_interval = interval;
      scrape_timeout = if interval == "1s" then "950ms" else "10s";
      params = { module = [ module ]; } // extraParams;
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
          replacement = "127.0.0.1:9115";
        }
      ];
    };
in
{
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
    };

    scrapeConfigs = [
      { job_name = "prometheus"; static_configs = [{ targets = [ "127.0.0.1:9090" ]; }]; }
      { job_name = "node"; static_configs = [{ targets = [ "127.0.0.1:9100" ]; }]; }
      { job_name = "grafana"; static_configs = [{ targets = [ "127.0.0.1:3000" ]; }]; }
      { job_name = "loki"; static_configs = [{ targets = [ "127.0.0.1:3100" ]; }]; }
      { job_name = "split-metrics"; static_configs = [{ targets = [ "127.0.0.1:9117" ]; }]; }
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
        job = "blackbox-http-tunnel";
        module = "http_via_tunnel";
        target = "https://x.com";
        path = "vpn-tunnel";
      })
      (mkProbe {
        job = "blackbox-http-direct";
        module = "http_via_direct";
        target = "https://github.com";
        path = "direct";
      })
      (mkProbe {
        job = "blackbox-tcp-wan";
        module = "tcp_internet";
        target = "1.1.1.1:443";
        path = "wan";
      })
      (mkProbe {
        job = "blackbox-dns-direct";
        module = "dns_direct";
        target = "77.88.8.8:53";
        path = "dns";
        extraParams = { query = [ "github.com" ]; };
      })
    ];
  };
}
