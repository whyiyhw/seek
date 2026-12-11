package inventory

import (
	"errors"
	"log"
)

// ErrNegative is returned when an adjustment would leave negative stock.
var ErrNegative = errors.New("inventory: stock would go negative")

// Store holds items by SKU.
type Store struct {
	cfg   Config
	items map[string]*Item
}

// NewStore builds an empty store.
func NewStore(cfg Config) *Store {
	if cfg.Region == "" {
		cfg.Region = DefaultRegion
	}
	return &Store{cfg: cfg, items: map[string]*Item{}}
}

// Add registers an item.
func (s *Store) Add(it *Item) { s.items[it.SKU] = it }

// AdjustStock applies a signed delta (receipts > 0, shipments < 0).
// The adjustment is refused — stock left untouched — when it would
// drive OnHand below zero.
func (s *Store) AdjustStock(sku string, delta int) error {
	it, ok := s.items[sku]
	if !ok {
		return errors.New("inventory: unknown sku " + sku)
	}
	if it.OnHand+delta < 0 {
		log.Printf("refusing adjustment sku=%s delta=%d on_hand=%d", sku, delta, it.OnHand)
		return ErrNegative
	}
	it.OnHand += delta
	return nil
}

// Region reports the region this store serves.
func (s *Store) Region() string { return s.cfg.Region }
