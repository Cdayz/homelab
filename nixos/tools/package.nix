{
  buildGoModule,
}:

buildGoModule {
  pname = "nucbox-tools";
  version = "1.0.0";

  src = ./.;

  vendorHash = null;

  subPackages = [
    "cmd/make-singbox"
    "cmd/ruleset"
    "cmd/secrets"
    "cmd/split-metrics"
  ];

  meta = {
    description = "Nucbox helpers: sing-box config builder, antizapret rule-set updater, sops secrets sync, split-vpn metrics exporter";
  };
}
