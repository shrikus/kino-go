package trackers

// The index's scope. A KinoGo walks no catalog (the master does): its index is what its searches find, here and in
// the master database.

// IndexConfig: the index's scope
type IndexConfig struct {
	Cats []int `json:"cats"` // Newznab scope, most wanted first (adult trackers: 6000)
}

// UHD and HD first: those are what "Watch" wants; then the rest of films and series.
var defaultIndexCats = []int{2045, 5045, 2040, 5040, 2000, 5000}
