{ ... }:

{
  imports = [
    ./security.nix
    ./alloy.nix
    ./grafana.nix
    ./link-probe.nix
    ./loki.nix
    ./prometheus.nix
    ./split-metrics.nix
  ];
}
