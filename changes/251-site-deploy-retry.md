### Fixed

- The site's deploy (`pages.yml`) can be re-run: each attempt uploads its own artifact, where a second one of
  the same name always failed (#251). It also tries again by itself when GitHub's list of artifacts is
  behind the upload, so one hiccup no longer reverts a good train.
