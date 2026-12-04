{
  description = "File-scoped SOPS MCP server";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      sourceDate = self.lastModifiedDate or "19700101";
      date = builtins.concatStringsSep "." [
        (builtins.substring 0 4 sourceDate)
        (builtins.substring 4 2 sourceDate)
        (builtins.substring 6 2 sourceDate)
      ];
      revision = self.dirtyShortRev or self.shortRev or "unknown";
      version = "${date}-${revision}";
      systems = [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
      pkgsFor = system: nixpkgs.legacyPackages.${system};
    in
    {
      packages = forAllSystems (
        system:
        let
          pkgs = pkgsFor system;
        in
        {
          default = pkgs.buildGoModule {
            pname = "sops-mcp";
            inherit version;
            src = self;
            vendorHash = null;
            nativeBuildInputs = [ pkgs.makeWrapper ];
            nativeCheckInputs = [ pkgs.sops pkgs.age ];
            postInstall = ''
              wrapProgram "$out/bin/sops-mcp" --prefix PATH : "${pkgs.lib.makeBinPath [ pkgs.sops ]}"
            '';
            meta.mainProgram = "sops-mcp";
          };
        }
      );

      checks = forAllSystems (
        system:
        let
          pkgs = pkgsFor system;
        in
        {
          inherit (self.packages.${system}) default;
          lint = pkgs.runCommand "sops-mcp-lint" {
            nativeBuildInputs = [ pkgs.go pkgs.golangci-lint ];
          } ''
            export GOCACHE="$TMPDIR/go-cache" GOLANGCI_LINT_CACHE="$TMPDIR/lint-cache" GOFLAGS="-mod=vendor"
            cd ${self}
            golangci-lint run
            touch "$out"
          '';
        }
      );

      devShells = forAllSystems (
        system:
        let
          pkgs = pkgsFor system;
        in
        {
          default = pkgs.mkShell {
            packages = [ pkgs.go pkgs.sops pkgs.age pkgs.golangci-lint ];
            GOFLAGS = "-mod=vendor";
          };
        }
      );
    };
}
