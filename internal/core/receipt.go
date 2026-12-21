package core

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ReceiptTime is the start or end of a billed charging session on a receipt or statement.
// When DateOnly is true, the source gave a calendar day only (YYYY-MM-DD, as Factur-X
// format="102" often does); Time holds 00:00:00 UTC of that date, and matching interprets
// the day in the caller's time zone.
type ReceiptTime struct {
	Time     time.Time
	DateOnly bool
}

// String formats t as YYYY-MM-DD when date-only, or RFC 3339 in UTC otherwise.
func (t ReceiptTime) String() string {
	if t.DateOnly {
		return t.Time.UTC().Format(time.DateOnly)
	}
	return t.Time.UTC().Format(time.RFC3339)
}

// ReceiptLine is one billed charging session read from a receipt or statement (Runsten
// CSV or Factur-X / ZUGFeRD EN 16931 CII XML), aligned on EN 16931 business terms.
type ReceiptLine struct {
	File      string // source filename, when known
	FileIndex int    // 0-based index of the source file within an upload batch
	Row       int    // 1-based row/line index in the source

	Start ReceiptTime
	End   Value[ReceiptTime]

	// GrossMinor is what was paid (taxes included), in minor units of Currency when
	// Currency is an accepted ISO 4217 currency. GrossMajor keeps the decimal major-unit
	// value for display even when Currency is not accepted.
	GrossMinor int64
	GrossMajor float64
	Currency   string // ISO 4217 3-letter uppercase code (BT-5)

	BilledKWh        Value[float64] // optional billed grid energy (BT-129, unitCode="KWH")
	SellerName       string         // optional seller/provider name (BT-27)
	DeliveryLocation string         // optional station/city/address (BG-13 / BT-71)
	LineNote         string         // optional line note / item name (BT-127 / BT-153)
}

// ReceiptFingerprint returns a deterministic, cross-format deduplication key for the
// first occurrence of a receipt line: SHA-256 hex of the canonical normalized fields
// (period, gross amount, currency, billed energy rounded to Wh, normalized seller name
// and delivery location).
func ReceiptFingerprint(l ReceiptLine) string {
	return ReceiptFingerprintAt(l, 0)
}

// ReceiptFingerprintAt returns the deduplication key for the occurrence-th (0-based)
// copy of an otherwise identical line within one receipt or statement (for instance two
// back-to-back flat-fee sessions billed on the same day without kWh). Occurrence 0
// matches ReceiptFingerprint(l) so a single-session receipt deduplicates against the
// first copy on a monthly statement.
func ReceiptFingerprintAt(l ReceiptLine, occurrence int) string {
	if occurrence < 0 {
		occurrence = 0
	}
	var b strings.Builder
	b.WriteString("v1|")
	b.WriteString(l.Start.String())
	b.WriteByte('|')
	if l.End.OK {
		b.WriteString(l.End.V.String())
	}
	b.WriteByte('|')
	b.WriteString(strings.ToUpper(strings.TrimSpace(l.Currency)))
	b.WriteByte('|')
	if _, ok := CurrencyOf(l.Currency); ok {
		b.WriteString(strconv.FormatInt(l.GrossMinor, 10))
	} else {
		b.WriteString(strconv.FormatFloat(l.GrossMajor, 'f', -1, 64))
	}
	b.WriteByte('|')
	if l.BilledKWh.OK {
		b.WriteString(strconv.FormatInt(int64(math.Round(l.BilledKWh.V*1000)), 10))
	}
	b.WriteByte('|')
	writeLenPrefixed(&b, normalizeText(l.SellerName))
	b.WriteByte('|')
	writeLenPrefixed(&b, normalizeText(l.DeliveryLocation))
	if occurrence > 0 {
		b.WriteByte('|')
		b.WriteString(strconv.Itoa(occurrence))
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func writeLenPrefixed(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
}

func normalizeText(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// ReceiptNote combines a receipt's seller name and line note into one entered-cost note,
// avoiding duplication when lineNote already starts with seller, capped at maxRunes runes.
func ReceiptNote(seller, lineNote string, maxRunes int) string {
	seller = strings.TrimSpace(seller)
	lineNote = strings.TrimSpace(lineNote)
	var out string
	switch {
	case seller == "":
		out = lineNote
	case lineNote == "":
		out = seller
	case hasPrefixFold(lineNote, seller):
		out = lineNote
	default:
		out = seller + " — " + lineNote
	}
	if maxRunes <= 0 {
		return out
	}
	runes := []rune(out)
	if len(runes) <= maxRunes {
		return out
	}
	return string(runes[:maxRunes])
}

func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	return strings.EqualFold(s[:len(prefix)], prefix)
}

// ReceiptMatchStatus is the classification of one receipt line in a preview.
type ReceiptMatchStatus string

// Preview states for receipt matching.
const (
	ReceiptMatched          ReceiptMatchStatus = "matched"
	ReceiptAmbiguous        ReceiptMatchStatus = "ambiguous"
	ReceiptUnavailable      ReceiptMatchStatus = "unavailable"
	ReceiptUnmatched        ReceiptMatchStatus = "unmatched"
	ReceiptAlreadyImported  ReceiptMatchStatus = "already_imported"
	ReceiptConflict         ReceiptMatchStatus = "conflict"
	ReceiptCurrencyMismatch ReceiptMatchStatus = "currency_mismatch"
)

// ReceiptMatchParams controls how receipt lines are matched against derived charges.
type ReceiptMatchParams struct {
	// TimeBuffer widens a timestamped receipt's start and end to absorb clock skew and
	// charger authentication delays.
	TimeBuffer time.Duration
	// DateBuffer widens a date-only calendar day around midnight to catch sessions
	// crossing midnight.
	DateBuffer time.Duration
	// EnergyMargin is the relative tolerance around the charge's grid-side energy
	// (attributed grid purchases when supplied, otherwise selected charger total, then the maker's EnergyGridKWh, else battery energy
	// over the charge's efficiency).
	EnergyMargin float64
	// EnergyFloorKWh is the minimum absolute energy tolerance, so short top-ups are not
	// rejected by 1 % SoC integer rounding.
	EnergyFloorKWh float64
	// Location is the time zone used to interpret date-only receipt periods; UTC if nil.
	Location *time.Location
}

// DefaultReceiptMatchParams returns the default receipt matching parameters.
func DefaultReceiptMatchParams() ReceiptMatchParams {
	return ReceiptMatchParams{
		TimeBuffer:     15 * time.Minute,
		DateBuffer:     2 * time.Hour,
		EnergyMargin:   0.15,
		EnergyFloorKWh: 1.5,
		Location:       time.UTC,
	}
}

func (p ReceiptMatchParams) loc() *time.Location {
	if p.Location == nil {
		return time.UTC
	}
	return p.Location
}

// ReceiptLineWindow returns the UTC search interval [from, to] for one receipt line under p.
func ReceiptLineWindow(l ReceiptLine, p ReceiptMatchParams) (from, to time.Time) {
	loc := p.loc()
	if l.Start.DateOnly {
		y, m, d := l.Start.Time.UTC().Date()
		from = time.Date(y, m, d, 0, 0, 0, 0, loc).Add(-p.DateBuffer).UTC()
	} else {
		from = l.Start.Time.UTC().Add(-p.TimeBuffer)
	}
	if !l.End.OK {
		if l.Start.DateOnly {
			y, m, d := l.Start.Time.UTC().Date()
			to = time.Date(y, m, d, 0, 0, 0, 0, loc).AddDate(0, 0, 1).Add(p.DateBuffer).UTC()
		} else {
			to = l.Start.Time.UTC().Add(p.TimeBuffer)
		}
		return from, to
	}
	if l.End.V.DateOnly {
		y, m, d := l.End.V.Time.UTC().Date()
		to = time.Date(y, m, d, 0, 0, 0, 0, loc).AddDate(0, 0, 1).Add(p.DateBuffer).UTC()
	} else {
		to = l.End.V.Time.UTC().Add(p.TimeBuffer)
	}
	if to.Before(from) {
		to = from
	}
	return from, to
}

// ReceiptWindow returns the outer UTC interval covering every line in lines, so a caller
// can load only the candidate charges overlapping the uploaded statement(s).
func ReceiptWindow(lines []ReceiptLine, p ReceiptMatchParams) (from, to time.Time, ok bool) {
	for i, l := range lines {
		f, t := ReceiptLineWindow(l, p)
		if i == 0 || f.Before(from) {
			from = f
		}
		if i == 0 || t.After(to) {
			to = t
		}
		ok = true
	}
	return from, to, ok
}

// ReceiptCandidate is a derived charge of one of the account's vehicles that a receipt
// line may match.
type ReceiptCandidate struct {
	VehicleID string
	Charge    Charge
	// Entered is the entered cost currently attached to Charge, if any (from AttachCosts).
	Entered Value[EnteredCost]
	// Address is the reverse-geocoded address of Charge.Position when outside every place.
	Address string
}

// ReceiptMatchedCandidate pairs a candidate charge with what matching computed for it.
type ReceiptMatchedCandidate struct {
	Candidate ReceiptCandidate
	Place     Value[Place]
	// ExpectedGridKWh uses grid purchases for attributed sessions, otherwise the selected charger total, then the maker's EnergyGridKWh,
	// else the battery energy over the charge's efficiency (Place.Efficiency or CostParams).
	ExpectedGridKWh       Value[float64]
	ExpectedGridEstimated bool
}

// ReceiptMatch is the preview outcome for one ReceiptLine.
type ReceiptMatch struct {
	Line        ReceiptLine
	Fingerprint string
	Status      ReceiptMatchStatus
	// Candidates holds the matched charge (for matched/conflict) or the competing
	// candidates ordered best-fit first (for ambiguous/currency_mismatch); empty otherwise.
	Candidates []ReceiptMatchedCandidate
}

// MatchReceipts matches receipt lines across the account's derived charges without
// writing anything. Imported charges in candidates are ignored: only derived charges
// take entered costs, as AttachCosts does.
func MatchReceipts(
	pr Pricing,
	lines []ReceiptLine,
	candidates []ReceiptCandidate,
	existingFingerprints map[string]bool,
	p ReceiptMatchParams,
) []ReceiptMatch {
	// Precompute each derived candidate's place, grid-side energy, and location tokens.
	type prepared struct {
		cand       ReceiptCandidate
		place      Value[Place]
		gridKWh    Value[float64]
		uncertain  bool
		estimated  bool
		locTokens  map[string]bool
		mid        time.Time
		start, end time.Time
	}
	var cands []prepared
	for _, rc := range candidates {
		if rc.Charge.Import.OK {
			continue // derived charges only, as AttachCosts does
		}
		place, atPlace := PlaceOf(rc.Charge, pr.Places)
		gridKWh, eta := pr.billedEnergy(rc.Charge, place)
		estimated := eta.OK
		uncertain := rc.Charge.Measurement.AgreedKWh.OK
		if m := rc.Charge.Measurement.Selected; m != nil && m.Supply != nil {
			b := m.SupplyBalance()
			uncertain = b.Unknown > 0
			gridKWh = known(b.Grid)
			estimated = m.Supply.Method == "estimated"
		}
		if uncertain {
			gridKWh = Value[float64]{}
			estimated = false
		}
		var locText strings.Builder
		if atPlace {
			locText.WriteString(place.Name)
			locText.WriteByte(' ')
		}
		locText.WriteString(rc.Address)
		cStart, cEnd := rc.Charge.Start.After, rc.Charge.End.Before
		mid := cStart.Add(cEnd.Sub(cStart) / 2)
		cands = append(cands, prepared{
			cand:      rc,
			place:     Value[Place]{V: place, OK: atPlace},
			gridKWh:   gridKWh,
			estimated: estimated, uncertain: uncertain,
			locTokens: locationTokenSet(locText.String()),
			mid:       mid,
			start:     cStart,
			end:       cEnd,
		})
	}

	type scored struct {
		idx         int
		locHits     int
		timeDiff    time.Duration
		energyDelta float64
		hasEnergy   bool
	}

	type occKey struct {
		fileIndex int
		file      string
		base      string
	}
	fileOcc := make(map[occKey]int, len(lines))

	out := make([]ReceiptMatch, len(lines))
	seenFP := make(map[string]bool, len(lines))
	// tentative holds the candidate index claimed by a single-candidate match, or -1.
	tentative := make([]int, len(lines))
	claims := make([]int, len(cands))

	for i, l := range lines {
		tentative[i] = -1
		// Index identical lines within the same file (0, 1, ...) so back-to-back flat-fee
		// sessions on one statement get distinct fingerprints, while uploading a duplicate
		// copy of the same file still starts at 0 and deduplicates via seenFP.
		base := ReceiptFingerprint(l)
		key := occKey{fileIndex: l.FileIndex, file: l.File, base: base}
		occ := fileOcc[key]
		fileOcc[key] = occ + 1
		fp := base
		if occ > 0 {
			fp = ReceiptFingerprintAt(l, occ)
		}
		m := ReceiptMatch{Line: l, Fingerprint: fp}

		if !pr.Currency.OK {
			m.Status = ReceiptCurrencyMismatch
			out[i] = m
			continue
		}
		if existingFingerprints[fp] || seenFP[fp] {
			m.Status = ReceiptAlreadyImported
			out[i] = m
			continue
		}
		seenFP[fp] = true

		currencyMismatch := l.Currency != pr.Currency.V.Code

		from, to := ReceiptLineWindow(l, p)
		lineMid := from.Add(to.Sub(from) / 2)
		lineLocTokens := locationTokens(l.DeliveryLocation)

		var passing []scored
		for ci, pc := range cands {
			// Inclusive overlap: handles zero-duration reconstructed charges at an exact instant.
			if pc.start.After(to) || pc.end.Before(from) {
				continue
			}
			var energyDelta float64
			hasEnergy := l.BilledKWh.OK && pc.gridKWh.OK
			if hasEnergy {
				energyDelta = math.Abs(l.BilledKWh.V - pc.gridKWh.V)
				tol := max(pc.gridKWh.V*p.EnergyMargin, p.EnergyFloorKWh)
				if energyDelta > tol {
					// A rejected fallback could pass with the actual reading and tie on location.
					if pc.cand.Charge.Measurement.Reason == "unavailable" {
						m.Status = ReceiptUnavailable
					}
					continue
				}
			}
			hits := 0
			for _, tok := range lineLocTokens {
				if pc.locTokens[tok] {
					hits++
				}
			}
			td := pc.mid.Sub(lineMid)
			if td < 0 {
				td = -td
			}
			passing = append(passing, scored{
				idx:         ci,
				locHits:     hits,
				timeDiff:    td,
				energyDelta: energyDelta,
				hasEnergy:   hasEnergy,
			})
		}

		// Location is a tie-breaker only: when multiple candidates pass time+energy and
		// strictly one matches the receipt's location while every other has zero hits,
		// narrow to that unique location match.
		if len(passing) > 1 && len(lineLocTokens) > 0 {
			winner := -1
			for _, sc := range passing {
				if sc.locHits > 0 {
					if winner != -1 {
						winner = -2 // multiple match location: keep ambiguous
						break
					}
					winner = sc.idx
				}
			}
			if winner >= 0 {
				for _, sc := range passing {
					if sc.idx == winner {
						passing = []scored{sc}
						break
					}
				}
			}
		}

		// Even flat fees display expected energy. A candidate discarded by the
		// location tie-breaker, however, cannot change the winning charge.
		if m.Status == ReceiptUnavailable || slices.ContainsFunc(passing, func(sc scored) bool {
			return cands[sc.idx].cand.Charge.Measurement.Reason == "unavailable" || l.BilledKWh.OK && cands[sc.idx].uncertain
		}) {
			m.Status = ReceiptUnavailable
			out[i] = m
			continue
		}
		if len(passing) == 0 {
			if currencyMismatch {
				m.Status = ReceiptCurrencyMismatch
			} else {
				m.Status = ReceiptUnmatched
			}
			out[i] = m
			continue
		}

		slices.SortFunc(passing, func(a, b scored) int {
			if c := cmp.Compare(b.locHits, a.locHits); c != 0 {
				return c
			}
			if c := cmp.Compare(a.timeDiff, b.timeDiff); c != 0 {
				return c
			}
			if a.hasEnergy != b.hasEnergy {
				if a.hasEnergy {
					return -1
				}
				return 1
			}
			if a.hasEnergy {
				if c := cmp.Compare(a.energyDelta, b.energyDelta); c != 0 {
					return c
				}
			}
			ca, cb := cands[a.idx].cand, cands[b.idx].cand
			if c := ca.Charge.Start.After.Compare(cb.Charge.Start.After); c != 0 {
				return c
			}
			if c := ca.Charge.DetectedAt.Compare(cb.Charge.DetectedAt); c != 0 {
				return c
			}
			return cmp.Compare(ca.VehicleID, cb.VehicleID)
		})

		m.Candidates = make([]ReceiptMatchedCandidate, len(passing))
		for k, sc := range passing {
			pc := cands[sc.idx]
			m.Candidates[k] = ReceiptMatchedCandidate{
				Candidate:             pc.cand,
				Place:                 pc.place,
				ExpectedGridKWh:       pc.gridKWh,
				ExpectedGridEstimated: pc.estimated,
			}
		}

		switch {
		case currencyMismatch:
			// Keep candidates so the UI can let the user enter an exchange rate to
			// convert and attach the line, without competing with normal-currency claims.
			m.Status = ReceiptCurrencyMismatch
		case len(passing) > 1:
			m.Status = ReceiptAmbiguous
		default:
			tentative[i] = passing[0].idx
			claims[passing[0].idx]++
		}
		out[i] = m
	}

	// Resolve 1-to-1 claims: two lines claiming the same charge are both ambiguous.
	for i := range out {
		ci := tentative[i]
		if ci < 0 {
			continue
		}
		if claims[ci] > 1 {
			out[i].Status = ReceiptAmbiguous
			continue
		}
		if cands[ci].cand.Entered.OK {
			out[i].Status = ReceiptConflict
		} else {
			out[i].Status = ReceiptMatched
		}
	}

	return out
}

// locationTokens splits a location string into unique normalized tokens of at least 3
// runes (letters and digits) for soft location tie-breaking.
func locationTokens(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	seen := make(map[string]bool, len(parts))
	var out []string
	for _, p := range parts {
		if len([]rune(p)) < 3 || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func locationTokenSet(s string) map[string]bool {
	toks := locationTokens(s)
	if len(toks) == 0 {
		return nil
	}
	set := make(map[string]bool, len(toks))
	for _, t := range toks {
		set[t] = true
	}
	return set
}
