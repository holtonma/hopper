### Fixed

- `hopper list`, `next` and `queue` stop with an error when GitHub gives only some of an item's labels (#189).
  They used to warn about more than 100 labels, and `next --label` could say "nothing to do" though an item had the label.
