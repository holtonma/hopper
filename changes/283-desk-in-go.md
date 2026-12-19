### Changed

- `hopper desk` (`brief`, `note` and `cursor`) and `hopper train note` are in the Go program (#283, part of #56). **Go is
  now needed for all of them**; until now only a part of the brief needed it. Without it they say so and exit 1, and
  another machine's brief names the machine that has no Go. Options, output, exit codes and files stay the same.
