# The documentation sites of ectobase and its providers. They share the theme in nix/docs/theme:
# the header with the switcher between the sites, the logo, fonts, palette and stylesheet. Another
# repository builds its site with mkSite from its pinned ectobase, so it gets changes of the theme
# when it moves the pin.
{
  # The Zensical theme directory. mkSite puts it at ectobase-theme next to the site's
  # zensical.toml, which must name it as custom_dir in [project.theme].
  theme = ../nix/docs/theme;

  # Fails when the navigation of a zensical.toml names a page that is missing from its docs_dir.
  checkNav = ../nix/docs/nav.py;

  # Builds the site of src, a directory with zensical.toml and its docs_dir. A link to a
  # page or a heading that is not there fails it: the strict build only sees links to Markdown
  # files, and lychee checks all others within the site. Zensical ignores missing pages in the
  # navigation, so checkNav runs first.
  mkSite = { pkgs, name, src }:
    pkgs.runCommand name { nativeBuildInputs = [ pkgs.zensical pkgs.python3 pkgs.lychee ]; } ''
      export HOME=$TMPDIR
      cp -r ${src} work
      chmod -R u+w work
      cd work
      cp -r --no-preserve=mode ${../nix/docs/theme} ectobase-theme
      python3 ${../nix/docs/nav.py} zensical.toml
      zensical build --strict --clean
      # lychee wants CAs even offline.
      SSL_CERT_FILE=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt lychee --offline --include-fragments --index-files index.html --no-progress --root-dir "$PWD/site" site
      cp -r site $out
    '';

  # Serves the site of the current directory while its pages are edited. The theme is linked, not
  # copied, when the repository has it.
  serve = { pkgs }:
    pkgs.writeShellApplication {
      name = "docs-serve";
      runtimeInputs = [ pkgs.zensical pkgs.git ];
      text = ''
        cd "$(git rev-parse --show-toplevel)"
        if [ -d nix/docs/theme ]; then
          ln -sfn nix/docs/theme ectobase-theme
        else
          ln -sfn ${../nix/docs/theme} ectobase-theme
        fi
        exec zensical serve "$@"
      '';
    };
}
