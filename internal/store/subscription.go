package store

import (
	"fmt"

	"github.com/jmoiron/sqlx"
)

// Subscription is a subscribed YouTube channel: its url and name. It mirrors
// playmark's Playmark.Subscriptions.Subscription, which persists the same
// fields (a subscription stores only the canonical channel URL and name).
type Subscription struct {
	ID   int64  `db:"id"`
	URL  string `db:"url"`
	Name string `db:"name"`
}

// SubscriptionStore is the CRUD context over the subscriptions table.
type SubscriptionStore struct {
	db *sqlx.DB
}

// NewSubscriptionStore returns a SubscriptionStore backed by db.
func NewSubscriptionStore(db *sqlx.DB) *SubscriptionStore {
	return &SubscriptionStore{db: db}
}

// List returns every subscription ordered by channel name, ascending
// (playmark's Subscriptions.list_subscriptions/1).
func (s *SubscriptionStore) List() ([]Subscription, error) {
	var subscriptions []Subscription
	if err := s.db.Select(&subscriptions,
		`SELECT id, url, name FROM subscriptions ORDER BY name ASC, id ASC`); err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}
	return subscriptions, nil
}

// Add inserts a subscription and returns it with its generated ID. A url
// already present in the table maps the unique-index violation to
// ErrAlreadySaved.
func (s *SubscriptionStore) Add(url, name string) (Subscription, error) {
	res, err := s.db.Exec(
		`INSERT INTO subscriptions (url, name, inserted_at, updated_at)
		 VALUES (?, ?, datetime('now'), datetime('now'))`,
		url, name)
	if err != nil {
		if isUniqueViolation(err) {
			return Subscription{}, fmt.Errorf("add subscription: %w", ErrAlreadySaved)
		}
		return Subscription{}, fmt.Errorf("add subscription: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Subscription{}, fmt.Errorf("subscription insert id: %w", err)
	}
	return Subscription{ID: id, URL: url, Name: name}, nil
}

// Delete removes the subscription with the given id.
func (s *SubscriptionStore) Delete(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM subscriptions WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete subscription %d: %w", id, err)
	}
	return nil
}
