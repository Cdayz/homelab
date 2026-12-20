{ pkgs, ... }:

let
  splitVpnMetrics = pkgs.writers.writePython3 "split-vpn-metrics" { } (
    builtins.readFile ./split-metrics.py
  );
in
{
  systemd.services.split-vpn-metrics = {
    description = "Export split-vpn/rule-set state as node_exporter textfile metrics";
    serviceConfig = {
      Type = "oneshot";
      ExecStart = "${splitVpnMetrics}";
      StateDirectory = "node-exporter-textfile";
      UMask = "0022";
      NoNewPrivileges = true;
      ProtectHome = true;
      PrivateTmp = true;
    };
  };

  systemd.timers.split-vpn-metrics = {
    wantedBy = [ "timers.target" ];
    timerConfig = {
      OnBootSec = "20s";
      OnUnitActiveSec = "60s";
      AccuracySec = "10s";
    };
  };
}
