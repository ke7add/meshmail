//go:build !linux

package radio

// Windows gives two interfaces different names by itself, and keeps them.
func steady(id string) string           { return id }
func steadyChip(path string) string     { return path }
func cardNow(id string) (string, error) { return id, nil }
func chipNow(id string) (string, error) { return id, nil }
