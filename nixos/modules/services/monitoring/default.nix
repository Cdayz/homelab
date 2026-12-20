{ ... }:

{
  imports = [
    ./security.nix
    ./alloy.nix
    ./grafana.nix
    ./loki.nix
    ./prometheus.nix
    ./split-metrics.nix
  ];
}
