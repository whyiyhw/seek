package inventory

// Item is one stock-keeping unit tracked by the warehouse.
type Item struct {
	SKU          string
	Name         string
	OnHand       int
	ReorderPoint int
	Discontinued bool
}
