package core

import (
	"strings"
	"testing"
	"time"
)

func TestReceiptFingerprint(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	base := ReceiptLine{
		Start:            ReceiptTime{Time: time.Date(2026, 9, 28, 18, 30, 0, 0, berlin)},
		End:              known(ReceiptTime{Time: time.Date(2026, 9, 28, 19, 15, 0, 0, berlin)}),
		GrossMinor:       1842,
		GrossMajor:       18.42,
		Currency:         "EUR",
		BilledKWh:        known(31.45),
		SellerName:       "EnBW  mobility+",
		DeliveryLocation: "Am Mantel,  Bruchsal",
	}
	sameInUTC := ReceiptLine{
		Start:            ReceiptTime{Time: time.Date(2026, 9, 28, 16, 30, 0, 0, time.UTC)},
		End:              known(ReceiptTime{Time: time.Date(2026, 9, 28, 17, 15, 0, 0, time.UTC)}),
		GrossMinor:       1842,
		GrossMajor:       18.42,
		Currency:         "EUR",
		BilledKWh:        known(31.4501), // rounds to same Wh (31450)
		SellerName:       "enbw mobility+",
		DeliveryLocation: "am mantel, bruchsal",
		LineNote:         "DC fast charge", // excluded from fingerprint
	}

	fp1 := ReceiptFingerprint(base)
	fp2 := ReceiptFingerprint(sameInUTC)
	if fp1 != fp2 {
		t.Fatalf("equivalent lines produced different fingerprints:\n  %s\n  %s", fp1, fp2)
	}
	if len(fp1) != 64 {
		t.Fatalf("fingerprint length = %d, want 64 hex chars", len(fp1))
	}

	// Changing any canonical field (including delivery_location) changes the fingerprint.
	diffAmount := sameInUTC
	diffAmount.GrossMinor = 1843
	if ReceiptFingerprint(diffAmount) == fp1 {
		t.Error("amount change did not change fingerprint")
	}

	diffLoc := sameInUTC
	diffLoc.DeliveryLocation = "Karlsruhe"
	if ReceiptFingerprint(diffLoc) == fp1 {
		t.Error("delivery_location change did not change fingerprint")
	}

	// Delimiter characters inside text fields must not cause cross-field collisions.
	splitA := sameInUTC
	splitA.SellerName, splitA.DeliveryLocation = "ACME|North", "South"
	splitB := sameInUTC
	splitB.SellerName, splitB.DeliveryLocation = "ACME", "North|South"
	if ReceiptFingerprint(splitA) == ReceiptFingerprint(splitB) {
		t.Error("delimiter boundary collision between seller_name and delivery_location")
	}

	dateOnly := sameInUTC
	dateOnly.Start = ReceiptTime{Time: time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC), DateOnly: true}
	if ReceiptFingerprint(dateOnly) == fp1 {
		t.Error("date-only vs timestamp produced same fingerprint")
	}

	unknownCur := sameInUTC
	unknownCur.Currency = "HUF"
	unknownCur.GrossMajor = 7500
	if fp := ReceiptFingerprint(unknownCur); len(fp) != 64 || fp == fp1 {
		t.Errorf("unknown currency fingerprint = %q", fp)
	}

	// Occurrence index distinguishes identical lines within one statement while keeping
	// occurrence 0 identical to ReceiptFingerprint.
	if ReceiptFingerprintAt(base, 0) != fp1 {
		t.Error("occurrence 0 must match ReceiptFingerprint")
	}
	if ReceiptFingerprintAt(base, -1) != fp1 {
		t.Error("negative occurrence should clamp to 0")
	}
	occ1 := ReceiptFingerprintAt(base, 1)
	occ2 := ReceiptFingerprintAt(base, 2)
	if occ1 == fp1 || occ2 == fp1 || occ1 == occ2 {
		t.Errorf("occurrence fingerprints collided: occ0=%s occ1=%s occ2=%s", fp1, occ1, occ2)
	}
	// A delivery_location ending with "|1" at occurrence 0 must not collide with occurrence 1.
	locPipe := sameInUTC
	locPipe.DeliveryLocation = "bruchsal|1"
	locPlain := sameInUTC
	locPlain.DeliveryLocation = "bruchsal"
	if ReceiptFingerprintAt(locPipe, 0) == ReceiptFingerprintAt(locPlain, 1) {
		t.Error("delivery_location suffix collided with occurrence index")
	}
}

func TestReceiptNote(t *testing.T) {
	tests := []struct {
		name     string
		seller   string
		lineNote string
		maxRunes int
		want     string
	}{
		{"both empty", "", "", 500, ""},
		{"seller only", "  EnBW  ", "", 500, "EnBW"},
		{"note only", "", "  DC 150 kW  ", 500, "DC 150 kW"},
		{"combined", "EnBW", "DC 150 kW", 500, "EnBW — DC 150 kW"},
		{"dedup prefix", "EnBW", "enbw mobility+ DC", 500, "enbw mobility+ DC"},
		{"rune cap", "Übung", "Straße", 6, "Übung "},
		{"no cap", "A", "B", 0, "A — B"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReceiptNote(tc.seller, tc.lineNote, tc.maxRunes); got != tc.want {
				t.Errorf("ReceiptNote(%q, %q, %d) = %q, want %q", tc.seller, tc.lineNote, tc.maxRunes, got, tc.want)
			}
		})
	}
	long := ReceiptNote("IONITY", strings.Repeat("ä", 600), 500)
	if len([]rune(long)) != 500 {
		t.Errorf("truncated rune length = %d, want 500", len([]rune(long)))
	}
}

func TestReceiptWindow(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	p := DefaultReceiptMatchParams()
	p.Location = berlin

	if _, _, ok := ReceiptWindow(nil, p); ok {
		t.Fatal("empty lines should return ok=false")
	}

	tsLine := ReceiptLine{
		Start: ReceiptTime{Time: time.Date(2026, 9, 28, 16, 30, 0, 0, time.UTC)},
		End:   known(ReceiptTime{Time: time.Date(2026, 9, 28, 17, 15, 0, 0, time.UTC)}),
	}
	from, to := ReceiptLineWindow(tsLine, p)
	if !from.Equal(time.Date(2026, 9, 28, 16, 15, 0, 0, time.UTC)) ||
		!to.Equal(time.Date(2026, 9, 28, 17, 30, 0, 0, time.UTC)) {
		t.Errorf("timestamp window = [%v, %v]", from, to)
	}

	// Date-only in Europe/Berlin (CEST = UTC+2 on Sep 28):
	// day is [2026-09-27 22:00Z, 2026-09-28 22:00Z], +/- 2h -> [20:00Z, 24:00Z].
	dayLine := ReceiptLine{
		Start: ReceiptTime{Time: time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC), DateOnly: true},
	}
	from, to = ReceiptLineWindow(dayLine, p)
	if !from.Equal(time.Date(2026, 9, 27, 20, 0, 0, 0, time.UTC)) ||
		!to.Equal(time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("date-only window = [%v, %v]", from, to)
	}

	// Multi-line outer window spans both lines.
	outerFrom, outerTo, ok := ReceiptWindow([]ReceiptLine{tsLine, dayLine}, p)
	if !ok || !outerFrom.Equal(from) || !outerTo.Equal(to) {
		t.Errorf("outer window = [%v, %v] ok=%v", outerFrom, outerTo, ok)
	}
}

func TestMatchReceipts(t *testing.T) {
	eur, _ := CurrencyOf("EUR")
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	ts := func(day, hh, mm int) time.Time {
		return time.Date(2026, 9, day, hh, mm, 0, 0, time.UTC)
	}
	posBruchsal := Position{Lat: 49.124, Lon: 8.598}
	posKarlsruhe := Position{Lat: 49.006, Lon: 8.403}
	posHome := Position{Lat: 48.856, Lon: 2.352}

	homePlace := Place{
		ID: "place-home", Name: "Home Wallbox", Position: posHome, RadiusM: 100,
		Efficiency: known(0.80), // custom place efficiency override
	}
	pricing := Pricing{
		Currency: known(eur),
		Places:   []Place{homePlace},
		Params:   DefaultCostParams(),
	}
	params := DefaultReceiptMatchParams()
	params.Location = berlin

	dcCharge := ReceiptCandidate{
		VehicleID: "veh-1",
		Charge: Charge{
			DetectedAt:   ts(28, 16, 32),
			Start:        Bounds{After: ts(28, 16, 30), Before: ts(28, 16, 32)},
			End:          Bounds{After: ts(28, 17, 10), Before: ts(28, 17, 12)},
			Type:         known(DC),
			EnergySoCKWh: known(30.0), // expected grid = 30 / 0.95 = 31.58 kWh
			Position:     known(posBruchsal),
		},
		Address: "Am Mantel, Bruchsal",
	}
	acHomeCharge := ReceiptCandidate{
		VehicleID: "veh-2",
		Charge: Charge{
			DetectedAt:   ts(27, 20, 5),
			Start:        Bounds{After: ts(27, 20, 0), Before: ts(27, 20, 5)},
			End:          Bounds{After: ts(27, 23, 0), Before: ts(27, 23, 5)},
			Type:         known(AC),
			EnergySoCKWh: known(20.0), // place efficiency 0.80 -> expected grid = 25.0 kWh
			Position:     known(posHome),
		},
	}
	bmwGridCharge := ReceiptCandidate{
		VehicleID: "veh-2",
		Charge: Charge{
			DetectedAt:    ts(26, 10, 5),
			Start:         Bounds{After: ts(26, 10, 0), Before: ts(26, 10, 5)},
			End:           Bounds{After: ts(26, 10, 45), Before: ts(26, 10, 50)},
			Type:          known(DC),
			EnergySoCKWh:  known(18.0),
			EnergyGridKWh: known(20.0), // maker recorded grid energy directly
		},
	}
	importedCharge := ReceiptCandidate{
		VehicleID: "veh-1",
		Charge: Charge{
			DetectedAt:   ts(25, 12, 0),
			Start:        Bounds{After: ts(25, 12, 0), Before: ts(25, 12, 0)},
			End:          Bounds{After: ts(25, 12, 30), Before: ts(25, 12, 30)},
			Import:       known(Import{Source: "teslamate", SourceID: "42"}),
			EnergySoCKWh: known(20.0),
		},
	}
	shortCharge := ReceiptCandidate{
		VehicleID: "veh-1",
		Charge: Charge{
			DetectedAt:   ts(24, 9, 0),
			Start:        Bounds{After: ts(24, 9, 0), Before: ts(24, 9, 2)},
			End:          Bounds{After: ts(24, 9, 15), Before: ts(24, 9, 17)},
			Type:         known(AC),
			EnergySoCKWh: known(2.0), // expected grid = 2.27 kWh; floor 1.5 kWh allows 3.6 kWh
		},
	}

	t.Run("matches across multiple vehicles with core efficiency and maker grid energy", func(t *testing.T) {
		lines := []ReceiptLine{
			{
				Row: 2, Start: ReceiptTime{Time: ts(28, 16, 40)}, End: known(ReceiptTime{Time: ts(28, 17, 20)}),
				GrossMinor: 1842, GrossMajor: 18.42, Currency: "EUR", BilledKWh: known(32.5), SellerName: "EnBW",
			},
			{
				Row: 3, Start: ReceiptTime{Time: ts(27, 20, 0)},
				GrossMinor: 800, GrossMajor: 8.00, Currency: "EUR", BilledKWh: known(25.5), SellerName: "Wallbox",
			},
			{
				Row: 4, Start: ReceiptTime{Time: ts(26, 10, 0)}, End: known(ReceiptTime{Time: ts(26, 10, 48)}),
				GrossMinor: 1100, GrossMajor: 11.00, Currency: "EUR", BilledKWh: known(20.4), SellerName: "IONITY",
			},
			{
				Row: 5, Start: ReceiptTime{Time: ts(25, 12, 0)}, End: known(ReceiptTime{Time: ts(25, 12, 30)}),
				GrossMinor: 900, GrossMajor: 9.00, Currency: "EUR", BilledKWh: known(21.0), SellerName: "Tesla",
			},
			{
				Row: 6, Start: ReceiptTime{Time: ts(24, 9, 0)},
				GrossMinor: 200, GrossMajor: 2.00, Currency: "EUR", BilledKWh: known(3.5), SellerName: "City",
			},
		}
		got := MatchReceipts(pricing, lines, []ReceiptCandidate{dcCharge, acHomeCharge, bmwGridCharge, importedCharge, shortCharge}, nil, params)

		if got[0].Status != ReceiptMatched || len(got[0].Candidates) != 1 || got[0].Candidates[0].Candidate.VehicleID != "veh-1" ||
			!got[0].Candidates[0].ExpectedGridEstimated {
			t.Errorf("row 2 = %+v, want matched veh-1 estimated", got[0])
		}
		if got[1].Status != ReceiptMatched || got[1].Candidates[0].Candidate.VehicleID != "veh-2" ||
			got[1].Candidates[0].ExpectedGridKWh.V != 25.0 || !got[1].Candidates[0].Place.OK {
			t.Errorf("row 3 = %+v, want matched veh-2 with place efficiency 25 kWh", got[1])
		}
		if got[2].Status != ReceiptMatched || got[2].Candidates[0].ExpectedGridEstimated ||
			got[2].Candidates[0].ExpectedGridKWh.V != 20.0 {
			t.Errorf("row 4 = %+v, want matched maker grid energy (not estimated)", got[2])
		}
		if got[3].Status != ReceiptUnmatched {
			t.Errorf("row 5 (imported charge) = %s, want unmatched", got[3].Status)
		}
		if got[4].Status != ReceiptMatched {
			t.Errorf("row 6 (short charge within floor) = %s, want matched", got[4].Status)
		}
	})

	t.Run("energy outside margin and time outside 15m buffer are unmatched", func(t *testing.T) {
		lines := []ReceiptLine{
			{
				Row: 2, Start: ReceiptTime{Time: ts(28, 16, 30)}, End: known(ReceiptTime{Time: ts(28, 17, 10)}),
				GrossMinor: 3000, Currency: "EUR", BilledKWh: known(45.0), // expected 31.58 +/- 4.74 -> outside
			},
			{
				Row: 3, Start: ReceiptTime{Time: ts(28, 17, 30)}, // 18m after End.Before (17:12) -> outside 15m buffer
				GrossMinor: 1842, Currency: "EUR", BilledKWh: known(31.5),
			},
		}
		got := MatchReceipts(pricing, lines, []ReceiptCandidate{dcCharge}, nil, params)
		for i, g := range got {
			if g.Status != ReceiptUnmatched {
				t.Errorf("line %d = %s, want unmatched", i, g.Status)
			}
		}
	})

	t.Run("location breaks ties without rejecting a lone candidate", func(t *testing.T) {
		karlsruheCharge := ReceiptCandidate{
			VehicleID: "veh-1",
			Charge: Charge{
				DetectedAt:   ts(28, 11, 5),
				Start:        Bounds{After: ts(28, 11, 0), Before: ts(28, 11, 5)},
				End:          Bounds{After: ts(28, 11, 40), Before: ts(28, 11, 45)},
				Type:         known(DC),
				EnergySoCKWh: known(30.0),
				Position:     known(posKarlsruhe),
			},
			Address: "Kriegsstraße, Karlsruhe",
		}
		dayOnly := ReceiptTime{Time: time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC), DateOnly: true}
		lines := []ReceiptLine{
			// Two charges on Sep 28 with same energy, no location -> ambiguous
			{Row: 2, Start: dayOnly, GrossMinor: 1800, Currency: "EUR", BilledKWh: known(31.5)},
			// Same day, location names Bruchsal -> uniquely narrowed to dcCharge
			{Row: 3, Start: dayOnly, GrossMinor: 1850, Currency: "EUR", BilledKWh: known(31.5), DeliveryLocation: "76646 Bruchsal"},
		}
		missing := karlsruheCharge
		missing.Charge.Measurement.Reason = "unavailable"
		narrowed := MatchReceipts(pricing, lines, []ReceiptCandidate{dcCharge, missing}, nil, params)
		if narrowed[0].Status != ReceiptUnavailable || narrowed[1].Status != ReceiptMatched {
			t.Fatal(narrowed)
		}
		missing.Address = "Bruchsal"
		missing.Charge.EnergySoCKWh = known(1.0)
		rejected := MatchReceipts(pricing, lines[1:], []ReceiptCandidate{dcCharge, karlsruheCharge, missing}, nil, params)
		if rejected[0].Status != ReceiptUnavailable || len(rejected[0].Candidates) != 0 {
			t.Fatal(rejected)
		}
		got := MatchReceipts(pricing, lines, []ReceiptCandidate{dcCharge, karlsruheCharge}, nil, params)
		if got[0].Status != ReceiptAmbiguous || len(got[0].Candidates) != 2 {
			t.Errorf("row 2 = %s (%d cands), want ambiguous (2)", got[0].Status, len(got[0].Candidates))
		}
		if got[1].Status != ReceiptMatched || len(got[1].Candidates) != 1 ||
			!got[1].Candidates[0].Candidate.Charge.DetectedAt.Equal(dcCharge.Charge.DetectedAt) {
			t.Errorf("row 3 = %+v, want matched Bruchsal charge", got[1])
		}

		// Lone candidate with an unrelated delivery_location still matches (tie-breaker only).
		lone := MatchReceipts(pricing, []ReceiptLine{
			{Row: 2, Start: ReceiptTime{Time: ts(28, 16, 30)}, GrossMinor: 1800, Currency: "EUR", DeliveryLocation: "Unknown Station XYZ"},
		}, []ReceiptCandidate{dcCharge}, nil, params)
		if lone[0].Status != ReceiptMatched {
			t.Errorf("lone candidate with mismatched location = %s, want matched", lone[0].Status)
		}

		// Two same-day flat-rate lines (same date, amount, seller, no kWh) differing only
		// in delivery_location get distinct fingerprints and each matches its own charge.
		sameDayFlat := []ReceiptLine{
			{Row: 2, Start: dayOnly, GrossMinor: 500, Currency: "EUR", SellerName: "City", DeliveryLocation: "Bruchsal"},
			{Row: 3, Start: dayOnly, GrossMinor: 500, Currency: "EUR", SellerName: "City", DeliveryLocation: "Karlsruhe"},
		}
		flatGot := MatchReceipts(pricing, sameDayFlat, []ReceiptCandidate{dcCharge, karlsruheCharge}, nil, params)
		if flatGot[0].Status != ReceiptMatched || !flatGot[0].Candidates[0].Candidate.Charge.DetectedAt.Equal(dcCharge.Charge.DetectedAt) ||
			flatGot[1].Status != ReceiptMatched || !flatGot[1].Candidates[0].Candidate.Charge.DetectedAt.Equal(karlsruheCharge.Charge.DetectedAt) {
			t.Errorf("same-day distinct locations = %+v, want both matched to their respective charges", flatGot)
		}
	})

	t.Run("ambiguous candidate sort is strictly transitive with mixed known/unknown energy", func(t *testing.T) {
		sameSpan := Charge{
			DetectedAt: ts(28, 16, 30),
			Start:      Bounds{After: ts(28, 16, 30), Before: ts(28, 16, 30)},
			End:        Bounds{After: ts(28, 17, 0), Before: ts(28, 17, 0)},
		}
		noEnergy := ReceiptCandidate{VehicleID: "veh-b", Charge: sameSpan}
		exactEnergy := ReceiptCandidate{VehicleID: "veh-c", Charge: sameSpan}
		exactEnergy.Charge.EnergyGridKWh = known(10.0)
		closeEnergy := ReceiptCandidate{VehicleID: "veh-a", Charge: sameSpan}
		closeEnergy.Charge.EnergyGridKWh = known(11.0)

		line := []ReceiptLine{{
			Row: 2, Start: ReceiptTime{Time: ts(28, 16, 30)}, End: known(ReceiptTime{Time: ts(28, 17, 0)}),
			GrossMinor: 500, Currency: "EUR", BilledKWh: known(10.0),
		}}
		// Check two opposite input orders yield the exact same deterministic output order:
		// exactEnergy (veh-c, delta 0) -> closeEnergy (veh-a, delta 1) -> noEnergy (veh-b, unknown).
		for _, perm := range [][]ReceiptCandidate{
			{noEnergy, exactEnergy, closeEnergy},
			{closeEnergy, noEnergy, exactEnergy},
		} {
			got := MatchReceipts(pricing, line, perm, nil, params)
			if got[0].Status != ReceiptAmbiguous || len(got[0].Candidates) != 3 {
				t.Fatalf("mixed energy = %+v, want ambiguous with 3 candidates", got[0])
			}
			gotOrder := []string{
				got[0].Candidates[0].Candidate.VehicleID,
				got[0].Candidates[1].Candidate.VehicleID,
				got[0].Candidates[2].Candidate.VehicleID,
			}
			if gotOrder[0] != "veh-c" || gotOrder[1] != "veh-a" || gotOrder[2] != "veh-b" {
				t.Errorf("candidate order = %v, want [veh-c veh-a veh-b]", gotOrder)
			}
		}
	})

	t.Run("1-to-1 collision makes both lines ambiguous", func(t *testing.T) {
		lines := []ReceiptLine{
			{Row: 2, Start: ReceiptTime{Time: ts(28, 16, 30)}, GrossMinor: 1800, Currency: "EUR", BilledKWh: known(31.5)},
			{Row: 3, Start: ReceiptTime{Time: ts(28, 16, 35)}, GrossMinor: 1850, Currency: "EUR", BilledKWh: known(32.0)},
		}
		got := MatchReceipts(pricing, lines, []ReceiptCandidate{dcCharge}, nil, params)
		if got[0].Status != ReceiptAmbiguous || got[1].Status != ReceiptAmbiguous {
			t.Errorf("collision statuses = %s, %s; want both ambiguous", got[0].Status, got[1].Status)
		}
	})

	t.Run("conflict, already_imported, and currency_mismatch", func(t *testing.T) {
		withCost := dcCharge
		withCost.Entered = known(EnteredCost{
			ChargeDetectedAt: dcCharge.Charge.DetectedAt,
			AmountMinor:      1500,
			Note:             "Manual entry",
		})
		lConflict := ReceiptLine{
			Row: 2, Start: ReceiptTime{Time: ts(28, 16, 30)}, GrossMinor: 1842, Currency: "EUR", BilledKWh: known(31.5),
		}
		lDupExisting := ReceiptLine{
			Row: 3, Start: ReceiptTime{Time: ts(27, 20, 0)}, GrossMinor: 800, Currency: "EUR", BilledKWh: known(25.0),
		}
		lDupBatch1 := ReceiptLine{
			File: "a.csv", FileIndex: 0, Row: 4, Start: ReceiptTime{Time: ts(26, 10, 0)}, GrossMinor: 1100, Currency: "EUR", BilledKWh: known(20.0),
		}
		lDupBatch2 := lDupBatch1
		lDupBatch2.File = "b.csv"
		lDupBatch2.FileIndex = 1
		lDupBatch2.Row = 2
		lWrongCur := ReceiptLine{
			Row: 6, Start: ReceiptTime{Time: ts(28, 16, 30)}, GrossMinor: 2000, GrossMajor: 20.0, Currency: "CHF",
		}

		existing := map[string]bool{ReceiptFingerprint(lDupExisting): true}
		got := MatchReceipts(pricing, []ReceiptLine{lConflict, lDupExisting, lDupBatch1, lDupBatch2, lWrongCur},
			[]ReceiptCandidate{withCost, acHomeCharge, bmwGridCharge}, existing, params)

		want := []ReceiptMatchStatus{
			ReceiptConflict,
			ReceiptAlreadyImported,
			ReceiptMatched,
			ReceiptAlreadyImported,
			ReceiptCurrencyMismatch,
		}
		for i, w := range want {
			if got[i].Status != w {
				t.Errorf("line %d status = %s, want %s", i, got[i].Status, w)
			}
		}

		// Account without currency set flags every line as currency_mismatch.
		noCur := pricing
		noCur.Currency = Value[Currency]{}
		gotNoCur := MatchReceipts(noCur, []ReceiptLine{lConflict}, []ReceiptCandidate{dcCharge}, nil, params)
		if gotNoCur[0].Status != ReceiptCurrencyMismatch {
			t.Errorf("without account currency = %s, want currency_mismatch", gotNoCur[0].Status)
		}
	})

	t.Run("identical flat-fee lines in one file get distinct occurrence fingerprints", func(t *testing.T) {
		// Unplugging and replugging back-to-back can produce two identical date-only
		// flat-fee lines without kWh on the same statement.
		flat1 := ReceiptLine{
			File:       "sept.csv",
			FileIndex:  0,
			Row:        2,
			Start:      ReceiptTime{Time: time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC), DateOnly: true},
			GrossMinor: 500,
			GrossMajor: 5.0,
			Currency:   "EUR",
			SellerName: "FlatCharge",
		}
		flat2 := flat1
		flat2.Row = 3

		// Two charges recorded that day: both lines get distinct fingerprints and show as
		// ambiguous (not already_imported), so each can be assigned to one charge.
		secondCharge := dcCharge
		secondCharge.Charge.DetectedAt = ts(28, 18, 0)
		secondCharge.Charge.Start = Bounds{After: ts(28, 17, 50), Before: ts(28, 17, 55)}
		secondCharge.Charge.End = Bounds{After: ts(28, 18, 30), Before: ts(28, 18, 35)}

		gotTwo := MatchReceipts(pricing, []ReceiptLine{flat1, flat2}, []ReceiptCandidate{dcCharge, secondCharge}, nil, params)
		if gotTwo[0].Status != ReceiptAmbiguous || gotTwo[1].Status != ReceiptAmbiguous {
			t.Fatalf("two charges statuses = %s, %s; want both ambiguous", gotTwo[0].Status, gotTwo[1].Status)
		}
		if gotTwo[0].Fingerprint != ReceiptFingerprintAt(flat1, 0) || gotTwo[1].Fingerprint != ReceiptFingerprintAt(flat1, 1) {
			t.Errorf("unexpected occurrence fingerprints:\n  [0]=%s\n  [1]=%s", gotTwo[0].Fingerprint, gotTwo[1].Fingerprint)
		}
		if gotTwo[0].Fingerprint == gotTwo[1].Fingerprint {
			t.Fatal("identical lines in one statement must get distinct fingerprints")
		}

		// Only one charge recorded that day: both lines still get distinct fingerprints and
		// both claim that charge -> both ambiguous (not already_imported).
		gotOne := MatchReceipts(pricing, []ReceiptLine{flat1, flat2}, []ReceiptCandidate{dcCharge}, nil, params)
		if gotOne[0].Status != ReceiptAmbiguous || gotOne[1].Status != ReceiptAmbiguous {
			t.Errorf("single charge statuses = %s, %s; want both ambiguous", gotOne[0].Status, gotOne[1].Status)
		}
		if len(gotOne[0].Candidates) != 1 || len(gotOne[1].Candidates) != 1 {
			t.Errorf("single charge candidates = %d, %d; want 1, 1", len(gotOne[0].Candidates), len(gotOne[1].Candidates))
		}

		// Re-importing the same statement once both are stored marks both already_imported.
		bothStored := map[string]bool{
			gotTwo[0].Fingerprint: true,
			gotTwo[1].Fingerprint: true,
		}
		gotReimport := MatchReceipts(pricing, []ReceiptLine{flat1, flat2}, []ReceiptCandidate{dcCharge, secondCharge}, bothStored, params)
		if gotReimport[0].Status != ReceiptAlreadyImported || gotReimport[1].Status != ReceiptAlreadyImported {
			t.Errorf("re-import statuses = %s, %s; want both already_imported", gotReimport[0].Status, gotReimport[1].Status)
		}

		// When only occurrence 0 was imported earlier (e.g. a single receipt), occurrence 1
		// on the monthly statement still matches cleanly.
		firstOnly := map[string]bool{gotTwo[0].Fingerprint: true}
		gotPartial := MatchReceipts(pricing, []ReceiptLine{flat1, flat2}, []ReceiptCandidate{secondCharge}, firstOnly, params)
		if gotPartial[0].Status != ReceiptAlreadyImported || gotPartial[1].Status != ReceiptMatched {
			t.Errorf("partial re-import statuses = %s, %s; want already_imported, matched", gotPartial[0].Status, gotPartial[1].Status)
		}

		// Uploading the same file twice in one batch (even with identical filenames) resets
		// occurrence per FileIndex, so the duplicate copy is caught as already_imported.
		copy1 := flat1
		copy1.FileIndex = 1
		copy2 := flat2
		copy2.FileIndex = 1
		gotDupFile := MatchReceipts(pricing, []ReceiptLine{flat1, flat2, copy1, copy2}, []ReceiptCandidate{dcCharge, secondCharge}, nil, params)
		if gotDupFile[0].Status != ReceiptAmbiguous || gotDupFile[1].Status != ReceiptAmbiguous ||
			gotDupFile[2].Status != ReceiptAlreadyImported || gotDupFile[3].Status != ReceiptAlreadyImported {
			t.Errorf("duplicate file upload statuses = [%s %s %s %s], want [ambiguous ambiguous already_imported already_imported]",
				gotDupFile[0].Status, gotDupFile[1].Status, gotDupFile[2].Status, gotDupFile[3].Status)
		}
	})

	t.Run("currency_mismatch keeps matching candidates without blocking same-currency claims", func(t *testing.T) {
		chfLine := ReceiptLine{
			Row: 2, Start: ReceiptTime{Time: ts(28, 16, 30)}, GrossMinor: 2000, GrossMajor: 20.0, Currency: "CHF", BilledKWh: known(31.5),
		}
		eurLine := ReceiptLine{
			Row: 3, Start: ReceiptTime{Time: ts(28, 16, 30)}, GrossMinor: 1842, GrossMajor: 18.42, Currency: "EUR", BilledKWh: known(31.5),
		}
		chfUnmatched := ReceiptLine{
			Row: 4, Start: ReceiptTime{Time: ts(20, 10, 0)}, GrossMinor: 1200, GrossMajor: 12.0, Currency: "CHF",
		}
		got := MatchReceipts(pricing, []ReceiptLine{chfLine, eurLine, chfUnmatched}, []ReceiptCandidate{dcCharge}, nil, params)
		if got[0].Status != ReceiptCurrencyMismatch || len(got[0].Candidates) != 1 {
			t.Errorf("chf matched line = (%s, %d candidates), want (currency_mismatch, 1)", got[0].Status, len(got[0].Candidates))
		}
		if got[1].Status != ReceiptMatched {
			t.Errorf("eur line status = %s, want matched (not blocked by currency_mismatch)", got[1].Status)
		}
		if got[2].Status != ReceiptCurrencyMismatch || len(got[2].Candidates) != 0 {
			t.Errorf("chf unmatched line = (%s, %d candidates), want (currency_mismatch, 0)", got[2].Status, len(got[2].Candidates))
		}

		// Once a foreign-currency line has been converted and applied, re-importing it is
		// recognized as already_imported instead of prompting for conversion again.
		existing := map[string]bool{got[0].Fingerprint: true}
		gotRe := MatchReceipts(pricing, []ReceiptLine{chfLine}, []ReceiptCandidate{dcCharge}, existing, params)
		if gotRe[0].Status != ReceiptAlreadyImported || len(gotRe[0].Candidates) != 0 {
			t.Errorf("re-imported foreign line = (%s, %d candidates), want (already_imported, 0)", gotRe[0].Status, len(gotRe[0].Candidates))
		}
	})
}
