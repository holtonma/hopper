### Fixed

- The map that `hopper map install` keeps running uses the `gh` login in `GH_CONFIG_DIR` when that is set as you
  install it (#264). Before, it looked in gh's default folder, and showed a board error or used another
  account. If you set `GH_CONFIG_DIR`, run the same install command again.
