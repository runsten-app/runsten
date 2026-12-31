package core

import "math"

// GeoCell is a square of 10⁻⁴ degrees (about 11 m of latitude) holding positions that
// share an address: the positions a geocoder is asked for, and the key of its answers.
// A cell is not a place: it tells no more than where the vehicle stood, give or take the
// precision of its positioning.
type GeoCell struct {
	LatE4, LonE4 int32 // the position in 10⁻⁴ degrees, rounded to the nearest
}

// CellOf is the cell holding a position.
func CellOf(p Position) GeoCell {
	return GeoCell{LatE4: int32(math.Round(p.Lat * 1e4)), LonE4: int32(math.Round(p.Lon * 1e4))}
}

// Center is the position a geocoder is asked for the cell.
func (c GeoCell) Center() Position {
	return Position{Lat: float64(c.LatE4) / 1e4, Lon: float64(c.LonE4) / 1e4}
}

// AddressSource is the data a geocoder found an address in, as it tells it, and the
// attribution that data's licence requires near the address: OpenStreetMap's for most,
// another's for some (Geoapify answers from OpenAddresses, Who's On First…), which varies
// from one address to the next. URL is the licence's page, empty when not told.
type AddressSource struct {
	Name, Attribution, URL string
}

// OpenStreetMap is the source of Nominatim's and OpenCage's addresses, and of those kept
// before their source was.
var OpenStreetMap = AddressSource{
	Name: "openstreetmap", Attribution: "© OpenStreetMap contributors", URL: "https://www.openstreetmap.org/copyright",
}

// Address is a geocoder's address of a position and its source; Text empty when it knew
// none.
type Address struct {
	Text   string
	Source AddressSource
	// Country is the position's, by its ISO 3166-1 alpha-2 code; empty when not told.
	Country string
}

// Credit is a geocoder's own credit, which its terms require near its addresses besides
// their source's (Geoapify's "Powered by Geoapify"): Text, linking to URL.
type Credit struct {
	Text, URL string
}
