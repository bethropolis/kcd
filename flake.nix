{
  description = "Lightweight, headless implementation of the KDE Connect protocol in Go";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
      in
      {
        packages.default = pkgs.buildGoModule {
          pname = "kcd";
          version = self.shortRev or "dirty";

          src = ./.;

          # Update when go.sum changes: nix build 2>&1 | grep 'got:' | awk '{print $2}'
          vendorHash = "sha256-CxiH70WFgYQKBCWTPm0xnBK88Xusx5JJHJBBK3oaDms=";

          subPackages = [ "cmd/kcd" ];

          env.CGO_ENABLED = "0";

          ldflags = [
            "-s" "-w"
            "-X main.version=${self.shortRev or "dirty"}"
          ];

          meta = with pkgs.lib; {
            description = "Headless KDE Connect daemon written in Go";
            homepage = "https://github.com/bethropolis/kcd";
            license = licenses.mit;
            maintainers = [ ];
            platforms = platforms.linux ++ platforms.darwin;
          };
        };

        apps.default = flake-utils.lib.mkApp {
          drv = self.packages.${system}.default;
        };
      }
    );
}
