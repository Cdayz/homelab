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

    rex = {
      url = "https://pkgs.superlogical.com/rex/nix/stable.tar.gz";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      sops-nix,
      disko,
      rex,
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
          rex.nixosModules.default
          ./hosts/nucbox/configuration.nix
        ];
      };
    };
}
