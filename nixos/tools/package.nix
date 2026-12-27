{
  buildGoModule,
}:

buildGoModule {
  pname = "nucbox-tools";
  version = "1.0.0";

  src = ./.;

  vendorHash = null;

  subPackages = [
    "cmd/linkprobe"
    "cmd/make-singbox"
    "cmd/ruleset"
    "cmd/secrets"
    "cmd/split-autovpn"
    "cmd/split-metrics"
  ];

  meta = {
    description = "Nucbox helpers: sing-box config builder, antizapret rule-set updater, sops secrets sync, split-autovpn dynamic bypass, split-vpn metrics exporter, ARP link probe";
  };
}
