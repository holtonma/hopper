### Added

- `hopper wake install` on Linux (#91) sets up a systemd user timer; before, it only printed a
  cron line. It says when lingering is off, since the timer then stops at logout, and when your
  crontab still runs `hopper wake run`. `uninstall` removes the timer. Without a systemd user
  session you still get the cron line. Only one `wake run` goes at a time now, so two at once
  can't both send `continue`. A relative folder in your `PATH` is written as an absolute one.
