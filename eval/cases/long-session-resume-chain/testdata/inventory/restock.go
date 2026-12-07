package inventory

// Request is a restock order raised for one SKU.
type Request struct {
	SKU      string
	Quantity int
	Policy   string
}

// needsRestock reports whether on-hand stock has fallen under the
// reorder point plus RestockMargin percent. Discontinued items never
// restock.
func needsRestock(it *Item) bool {
	if it.Discontinued {
		return false
	}
	threshold := it.ReorderPoint + it.ReorderPoint*RestockMargin/100
	return it.OnHand < threshold
}

// PlanRestock returns one Request per item that needs restocking,
// ordering enough to reach twice the reorder point.
func (s *Store) PlanRestock() []Request {
	var out []Request
	for _, it := range s.items {
		if needsRestock(it) {
			out = append(out, Request{
				SKU:      it.SKU,
				Quantity: 2*it.ReorderPoint - it.OnHand,
				Policy:   RestockPolicy,
			})
		}
	}
	return out
}
