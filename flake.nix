{
  description = "s1m - a TUI for AWS Parameter Store and Secrets Manager";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      version = "v" + nixpkgs.lib.trim (builtins.readFile ./VERSION);
    in
    {
      packages = forAllSystems (pkgs: {
        s1m = pkgs.buildGoModule {
          pname = "s1m";
          inherit version;
          src = self;
          vendorHash = "sha256-Ex/4W46MvXZT6qVWp27jLG3Zxme3NKoFUR754dixO/w=";
          subPackages = [ "cmd/s1m" ];
          env.CGO_ENABLED = 0;
          ldflags = [
            "-s"
            "-w"
            "-X main.Version=${version}"
          ];

          # Copying to the clipboard shells out to wl-copy / xclip on Linux.
          nativeBuildInputs = pkgs.lib.optionals pkgs.stdenv.isLinux [ pkgs.makeWrapper ];
          postInstall = pkgs.lib.optionalString pkgs.stdenv.isLinux ''
            wrapProgram $out/bin/s1m --suffix PATH : ${
              pkgs.lib.makeBinPath [
                pkgs.wl-clipboard
                pkgs.xclip
              ]
            }
          '';

          meta = {
            description = "A TUI for AWS Parameter Store and Secrets Manager";
            homepage = "https://github.com/alexraskin/s1m";
            license = pkgs.lib.licenses.mit;
            mainProgram = "s1m";
          };
        };
        default = self.packages.${pkgs.stdenv.hostPlatform.system}.s1m;
      });

      overlays.default = final: _prev: {
        s1m = self.packages.${final.stdenv.hostPlatform.system}.s1m;
      };
    };
}
