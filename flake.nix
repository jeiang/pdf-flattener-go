{
  description = "pdf-flattener-go: turn any PDF into a static, standardized set of pages, in pure Go";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = {
    self,
    nixpkgs,
  }: let
    inherit (nixpkgs) lib;
    systems = ["x86_64-linux" "aarch64-linux" "aarch64-darwin"];
    forAllSystems = f: lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
  in {
    devShells = forAllSystems (pkgs: {
      default = pkgs.mkShellNoCC {
        packages = with pkgs; [go gopls alejandra];
      };

      # Independent PDF tools the fidelity and benchmark harnesses compare against.
      verify = pkgs.mkShell {
        packages = with pkgs;
          [
            go
            qpdf
            mupdf
            poppler-utils
            ghostscript
            pdfcpu
            jbig2enc
            jbig2dec
            openjpeg
            libtiff
            libdeflate
            brotli
            python3
            hyperfine
            unzip
          ]
          ++ lib.optionals stdenv.hostPlatform.isLinux [perf bubblewrap strace qemu-user time];
      };
    });

    formatter = forAllSystems (pkgs: pkgs.alejandra);
  };
}
