package screens

func (a *App) helpRows() []row {
	texts := []string{
		"↑ ↓ or k j   move",
		"PgUp PgDn    a page",
		"Home End     the first, the last",
		"Enter        open a repo, an item or a PR",
		"o            open the item or PR in a browser",
		"a            a repo's open issues, all of them",
		"/            search them as you type",
		"l            filter them by a label",
		"Esc          back to where you were",
		"r            read again now",
		"?            this help; any key closes it",
		"q, Ctrl-C    quit",
		"",
		"Home: what needs you, then each repo: lanes",
		"busy, items ready to take, doing (in",
		"progress), in review, and needs you.",
		"The board only looks: it changes nothing.",
	}
	if a.Where != "" {
		texts = append(texts, "Running "+a.Where+".")
	}
	var rows []row
	for _, text := range texts {
		rows = append(rows, line(text, Plain))
	}
	return rows
}
