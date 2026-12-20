{ ... }:

{
  environment.etc."alloy/config.alloy".text = ''
    loki.write "local" {
      endpoint { url = "http://127.0.0.1:3100/loki/api/v1/push" }
    }

    discovery.relabel "journal" {
      targets = []

      rule {
        source_labels = ["__journal__systemd_unit"]
        target_label   = "unit"
      }
      rule {
        source_labels = ["__journal__hostname"]
        target_label   = "hostname"
      }
      rule {
        source_labels = ["__journal_priority_keyword"]
        target_label   = "level"
      }
    }

    loki.source.journal "systemd" {
      max_age       = "24h"
      forward_to    = [loki.write.local.receiver]
      relabel_rules = discovery.relabel.journal.rules
      labels = { job = "systemd-journal", host = "nucbox" }
    }
  '';

  services.alloy = {
    enable = true;
    configPath = "/etc/alloy";
    extraFlags = [
      "--disable-reporting"
      "--server.http.listen-addr=127.0.0.1:12345"
    ];
  };
}
