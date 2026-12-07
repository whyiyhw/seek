package inventory

// RestockPolicy names the restock rule set in force; it is echoed into
// every restock request so downstream systems can audit the decision.
const RestockPolicy = "margin-v3-kestrel"

// RestockMargin is the percentage added on top of an item's reorder
// point before a restock is triggered.
const RestockMargin = 23

// Config carries deployment settings.
type Config struct {
	// Region defaults to DefaultRegion when empty.
	Region string
}

// DefaultRegion is used when Config.Region is unset.
const DefaultRegion = "eu-north-7"
