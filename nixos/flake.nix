{
  description = "Homelab NixOS config";

  inputs = {
    nixpkgs = {
      url = "github:NixOS/nixpkgs/nixos-unstable";
    };

    sops-nix = {
      url = "github:Mic92/sops-nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    disko = {
      url = "github:nix-community/disko/latest";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      sops-nix,
      disko,
      ...
    }:
    {
      # Use the locked nixpkgs for the deployment client too, without the flake registry.
      packages = nixpkgs.lib.genAttrs nixpkgs.lib.systems.flakeExposed (system: {
        inherit (nixpkgs.legacyPackages.${system}) nixos-rebuild;
      });

      nixosConfigurations.nucbox = nixpkgs.lib.nixosSystem {
        system = "x86_64-linux";

        modules = [
          sops-nix.nixosModules.sops
          disko.nixosModules.disko
          ./hosts/nucbox/configuration.nix
        ];
      };
    };
}
