{ buildGoModule, lib }:

let
  # buildGoModule tests cmd/<name> only. Internal tests run separately in ci-tools.
  internalSources = lib.fileset.fileFilter (file: !lib.hasSuffix "_test.go" file.name) ./internal;

  # Each unit references just its own executable. Keep unrelated sources out of its store path.
  buildTool =
    name: packages:
    buildGoModule {
      pname = "nucbox-${name}";
      # The sqlite3 driver needs CGO on the Linux build host.
      env = lib.optionalAttrs (name == "split-autovpn") { CGO_ENABLED = "1"; };
      version = "1.0.0";
      src = lib.fileset.toSource {
        root = ./.;
        fileset = lib.fileset.unions (
          [
            ./go.mod
            ./go.sum
            ./vendor
            ./cmd/${name}
          ]
          ++ map (lib.fileset.intersection internalSources) packages
        );
      };
      vendorHash = null;
      subPackages = [ "cmd/${name}" ];
    };
in
{
  linkprobe = buildTool "linkprobe" [ ./internal/linkprobe ];
  make-singbox = buildTool "make-singbox" [
    ./internal/ruleset
    ./internal/singboxconf
    ./internal/splitconfig
  ];
  ruleset = buildTool "ruleset" [ ./internal/ruleset ];
  secrets = buildTool "secrets" [ ];
  split-autovpn = buildTool "split-autovpn" [
    ./internal/autovpn
    ./internal/splitconfig
  ];
  split-metrics = buildTool "split-metrics" [ ./internal/metrics ];
}
