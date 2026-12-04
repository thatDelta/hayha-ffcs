package vtop

// Trunc cuts s to n runes, ending with … when it was longer.
func Trunc(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
