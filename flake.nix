{
  # Everything needed to develop loadout: `direnv allow` (or `nix develop`), then `make ci`.
  # Optional: plain Go still builds and tests loadout (see README, Development).
  description = "loadout development shell";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  # nixpkgs 26.11 (unstable) dropped Intel Macs; 26.05 still carries them (security fixes until
  # the end of 2026). Used for x86_64-darwin only; drop both once that branch is gone.
  inputs.nixpkgs-x86-darwin.url = "github:NixOS/nixpkgs/nixpkgs-26.05-darwin";

  outputs = { self, nixpkgs, nixpkgs-x86-darwin }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      pkgsFor = system:
        (if system == "x86_64-darwin" then nixpkgs-x86-darwin else nixpkgs).legacyPackages.${system};
      forAll = f: nixpkgs.lib.genAttrs systems (system: f (pkgsFor system));
      # 26.05's pnpm 10 has known CVEs: the Intel-Mac shell takes unstable's pnpm 10 release
      # (the same platform-independent npm tarball every other system gets).
      pnpm10 = pkgs:
        if pkgs.stdenv.hostPlatform.system != "x86_64-darwin" then pkgs.pnpm_10
        else pkgs.pnpm_10.overrideAttrs (old: {
          inherit (nixpkgs.legacyPackages.aarch64-darwin.pnpm_10) version src;
          meta = old.meta // { knownVulnerabilities = [ ]; };
        });

      # AxeForging tools are not in nixpkgs: pinned release binaries, checked against the
      # SHA-256s each release publishes in checksums.txt. Static Go binaries, nothing to patch.
      release = pkgs: { name, version, hashes, binary ? (platform: "${name}-${platform}"),
                        asset ? (platform: "${name}-${platform}.tar.gz") }:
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
            url = "https://github.com/AxeForging/${name}/releases/download/v${version}/${asset platform}";
            sha256 = hashes.${platform};
          };
          sourceRoot = ".";
          installPhase = "install -Dm755 ${binary platform} $out/bin/${name}";
        };

      structlint = pkgs: release pkgs {
        name = "structlint";
        version = "0.7.0";
        binary = _: "structlint"; # its archive holds a plain `structlint`
        hashes = {
          linux-amd64 = "6a663a3d9d724b0239a00d671268d26a51484df9884b1e8d7fe49deeeb0c070e";
          linux-arm64 = "6c8184de4615840e676a65e1749ae0fd256c5a6099af8754438660aed4b827d1";
          darwin-amd64 = "9d14fc05d0bfd83f8f2cb8d3ece7210a2bc1e2d901674dbebf60a57a6457df00";
          darwin-arm64 = "1384db92be975e57b628353e3f07c0266abf13ecd20916c4c18ffd3c895d0e3a";
        };
      };

      dupehound = pkgs: release pkgs {
        name = "dupehound";
        version = "0.3.1";
        hashes = {
          linux-amd64 = "44a6e966b74803cd9ef69abc34185a079d1e9369a9e3a6a4addefb7aeb98a9a7";
          linux-arm64 = "58f326278593187c18ffffbd2a6113fe74a7aace18dca8ae453608c75f90cf4a";
          darwin-amd64 = "d798506fc42f98005422a43868d0d1e347eabd6b975e294939287dd9c51d0bb0";
          darwin-arm64 = "c5e120c2ec9d6c19bf1f4b3472fa2a6003cbec2f5b448c323ade6b20413d93b4";
        };
      };

      # The version AxeForging/gauntlet@v0.1.0 (CI's action) builds and runs.
      gauntlet = pkgs: release pkgs rec {
        name = "gauntlet";
        version = "0.1.0";
        asset = platform: "gauntlet_${version}_${builtins.replaceStrings [ "-" ] [ "_" ] platform}.tar.gz";
        binary = _: "gauntlet";
        hashes = {
          linux-amd64 = "ec82bc4326291b47fac45f4133cd4802c0ab9fef02bfcce904e76d5560074c85";
          linux-arm64 = "56622c315b39f18f85c8e080ce989ae9cbeb5263dd4d2d76e8e160e0842a8167";
          darwin-amd64 = "96e35ee10fc3ff271b4a433ae15520bd52db4fa2e737c2bc433e198231578a7c";
          darwin-arm64 = "e73f3d6d74e9fe83b60217284a213922a66fd8c4cfdd5890a0e82a8690efc622";
        };
      };
    in
    {
      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go golangci-lint gofumpt gotools govulncheck
            nodejs_24 (pnpm10 pkgs)
            lefthook (structlint pkgs) (dupehound pkgs) (gauntlet pkgs)
            gitleaks shellcheck actionlint
            goreleaser git gh coreutils # coreutils: `timeout` for the hooks on macOS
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

      # `nix flake check`: every system's shell evaluates, and this system's builds.
      checks = nixpkgs.lib.genAttrs systems (system: {
        shell = self.devShells.${system}.default;
      });
    };
}
