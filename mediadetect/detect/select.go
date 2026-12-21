package detect

// Choice is one numbered row of the listing: the number the user types.
type Choice struct {
	N       int
	Item    *MediaItem
	Variant Variant
}

// Flatten numbers every variant 1..N in display order. The CLI table and the
// -get selector both use this, so the numbers always agree.
func Flatten(res TidyResult) []Choice {
	var out []Choice
	n := 0
	for i := range res.Items {
		for _, v := range res.Items[i].Variants {
			n++
			out = append(out, Choice{N: n, Item: &res.Items[i], Variant: v})
		}
	}
	return out
}
