### Added

- The desk can be cleared or restarted at any time (#154). `hopper desk brief` says where everything
  stands: trains, lanes, conductors and their panes, reviews, what waits on you and what is next. It also
  asks the other machines named with `machine=SSH-HOST` in the config; one that can't be reached is one
  line. `hopper desk note` keeps what only the desk knows, and `hopper desk cursor` how far in the events
  log it is. `/desk` starts from them, so `/clear` and then `/desk` is a full refresh. An
  owner's answer that was only half applied is finished, and posted once. Lanes' claim
  records gain `block`, the Rex pane that has the item.
