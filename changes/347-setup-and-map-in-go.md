### Changed

- `hopper init`, `hopper doctor`, `hopper install-skill` and `hopper map` (with `--json`, `--lan`, `--link`,
  `--new-token`, `install` and `uninstall`) run in hopper's Go program now, with the same options, output
  and files (#347). Without Go they say what to install, as the other moved commands do, and `doctor` no
  longer lists the commands that need it.
