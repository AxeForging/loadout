{
  # Everything needed to develop loadout: `direnv allow` (or `nix develop`), then `make ci`.
  # Optional: plain Go still builds and tests loadout (see README, Development).
  description = "loadout development shell";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});

      # AxeForging tools are not in nixpkgs: pinned release binaries, checked against the
      # SHA-256s each release publishes in checksums.txt. Static Go binaries, nothing to patch.
      release = pkgs: { name, version, hashes, binary ? (platform: "${name}-${platform}") }:
        let
          platform = {
            x86_64-linux = "linux-amd64";
            aarch64-linux = "linux-arm64";
            x86_64-darwin = "darwin-amd64";
            aarch64-darwin = "darwin-arm64";
          }.${pkgs.stdenv.hostPlatform.system};
        in
        pkgs.stdenvNoCC.mkDerivation {
          pname = name;
          inherit version;
          src = pkgs.fetchurl {
            url = "https://github.com/AxeForging/${name}/releases/download/v${version}/${name}-${platform}.tar.gz";
            sha256 = hashes.${platform};
          };
          sourceRoot = ".";
          installPhase = "install -Dm755 ${binary platform} $out/bin/${name}";
        };

      structlint = pkgs: release pkgs {
        name = "structlint";
        version = "0.6.0";
        binary = _: "structlint"; # its archive holds a plain `structlint`
        hashes = {
          linux-amd64 = "c886a8443b50cb87d5fff70fddc95699667d2f44f6686301834cc78aa9e54814";
          linux-arm64 = "ca982ae0f2220bb327061aff1cd07597ac03b754767d5fb68023c97d8d8f8d19";
          darwin-amd64 = "5b99399792af9c6b11da3b844fbf14adaa8328362813748c7d3b11ed3ba95f37";
          darwin-arm64 = "a47e825255b248eea35ddf0f384e1f909758423a197035088d2b12c85d83b35d";
        };
      };

      dupehound = pkgs: release pkgs {
        name = "dupehound";
        version = "0.1.0";
        hashes = {
          linux-amd64 = "59fabfe745cbe6ba2fff3bacf3ba6b784476207a750956fb054e96acc0508f38";
          linux-arm64 = "92ce63cf130b9be87a9c9144182b31d9ebe85aa63e1cb8c711ca314ba7f4aaf5";
          darwin-amd64 = "c0a5bfdab068bd1b0c965a65e592d22fe603fcd0562cb31485fa1ddbfd635780";
          darwin-arm64 = "99867ae0ccb57dd693a0c390aa304eca7dd22aeb87168b93b8a8409ef40ffe50";
        };
      };
    in
    {
      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go golangci-lint gofumpt gotools
            nodejs_24 pnpm_10
            lefthook (structlint pkgs) (dupehound pkgs)
            goreleaser git gh
          ];

          # The Go above, never one downloaded because go.mod asks for a newer toolchain.
          GOTOOLCHAIN = "local";

          shellHook = ''
            # A GOROOT exported for another Go (e.g. /usr/local/go) would mix its compiler with this one.
            unset GOROOT
            # Git hooks: installed once per clone, quietly; skipped when lefthook's are already there.
            if hooks=$(git rev-parse --git-path hooks 2>/dev/null) && ! grep -qs lefthook "$hooks/pre-push"; then
              lefthook install >/dev/null 2>&1 || true
            fi
          '';
        };
      });
    };
}
