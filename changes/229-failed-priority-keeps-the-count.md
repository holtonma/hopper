### Fixed

- `hopper add` counts an item, and records it on the map, once it is on the board, even when setting its
  Status or priority then fails. The error names the item and the command that sets what is missing (#229).
- `hopper add --priority` finds out before it adds anything that the project doesn't have that priority (#229).
