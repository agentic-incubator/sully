package review

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Trips are put together from booking rows: flights, hotels, cars and tours booked for the same place
// around the same days are one trip.
//
// UNVERIFIED: the purchase table has no column for where or when a booking is for, so both are read
// from the row's short description, which the model was asked to write as "Flight to Lisbon,
// 2025-07-08 to 2025-07-15". A description written another way gives a trip without a place or
// without travel days; it is then named after the merchant and dated by the day it was booked. A
// destination and two dates on the purchase row would make this exact (see the final report).

// Trip is one journey.
type Trip struct {
	Place    string    // "Lisbon"; "" when no booking's description names one
	Merchant string    // who the first booking was with, for a trip without a place
	From, To time.Time // the travel days; zero when no booking's description gives them
	Booked   time.Time // when the first booking was made
	Bookings int
	Flights  int
	Nights   int
	Cost     []Amount // per currency
	Rows     []Row
}

// Travel is the travel section.
type Travel struct {
	Trips    []Trip // in the order they were travelled (or booked)
	Bookings int
	Flights  int
	Nights   int
}

var (
	// placeRE finds the place in "Flight to Lisbon", "Hotel in Kuwait City", "Car at Denver Airport".
	placeRE  = regexp.MustCompile(`\b(?:to|in|at)\s+(\p{Lu}[\p{L}'.-]*(?:\s+\p{Lu}[\p{L}'.-]*){0,2})`)
	isoDate  = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})\b`)
	nightsRE = regexp.MustCompile(`(?i)\b(\d{1,2})\s+nights?\b`)
	flightRE = regexp.MustCompile(`(?i)\bflights?\b`)
)

// tripGap is how far apart two bookings for one place may be and still be one trip.
const (
	tripGap    = 3 * 24 * time.Hour  // between travel days
	bookingGap = 21 * 24 * time.Hour // between booking days, when the travel days are not known
)

// booking is what a booking row's description says.
type booking struct {
	row      Row
	place    string
	from, to time.Time
	nights   int
	flight   bool
}

func readBooking(r Row) booking {
	b := booking{row: r, flight: flightRE.MatchString(r.Description)}
	if m := placeRE.FindStringSubmatch(r.Description); m != nil {
		b.place = strings.TrimRight(m[1], ".,'- ")
	}
	var days []time.Time
	for _, m := range isoDate.FindAllStringSubmatch(r.Description, 2) {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		day := time.Date(y, time.Month(mo), d, 12, 0, 0, 0, r.Date.Location())
		if day.Month() == time.Month(mo) && day.Day() == d { // a real day, not 2025-02-31
			days = append(days, day)
		}
	}
	if len(days) > 0 {
		b.from, b.to = days[0], days[len(days)-1]
		if b.to.Before(b.from) {
			b.from, b.to = b.to, b.from
		}
	}
	if m := nightsRE.FindStringSubmatch(r.Description); m != nil {
		b.nights, _ = strconv.Atoi(m[1])
	} else if !b.flight && !b.from.IsZero() {
		b.nights = int(b.to.Sub(b.from).Hours() / 24)
	}
	return b
}

// when is the day a booking is sorted and grouped by: the first travel day, else the booking day.
func (b booking) when() time.Time {
	if !b.from.IsZero() {
		return b.from
	}
	return b.row.Date
}

// travelOf groups the year's booking rows into trips.
func travelOf(rows []Row) Travel {
	var bookings []booking
	for _, r := range rows {
		if r.Kind == KindBooking {
			bookings = append(bookings, readBooking(r))
		}
	}
	sort.SliceStable(bookings, func(i, j int) bool { return bookings[i].when().Before(bookings[j].when()) })
	var out Travel
	costs := map[int]map[string]int64{}
	for _, b := range bookings {
		at := -1
		for i := range out.Trips {
			if sameTrip(out.Trips[i], b) {
				at = i
				break
			}
		}
		if at < 0 {
			out.Trips = append(out.Trips, Trip{Place: b.place, Merchant: b.row.Merchant, From: b.from, To: b.to, Booked: b.row.Date})
			at = len(out.Trips) - 1
			costs[at] = map[string]int64{}
		}
		t := &out.Trips[at]
		if t.Place == "" {
			t.Place = b.place
		}
		if !b.from.IsZero() && (t.From.IsZero() || b.from.Before(t.From)) {
			t.From = b.from
		}
		if b.to.After(t.To) {
			t.To = b.to
		}
		if b.row.Date.Before(t.Booked) {
			t.Booked = b.row.Date
		}
		t.Bookings++
		t.Nights += b.nights
		if b.flight {
			t.Flights++
		}
		t.Rows = append(t.Rows, b.row)
		costs[at][b.row.Currency] += b.row.AmountMinor
		out.Bookings++
		out.Nights += b.nights
		if b.flight {
			out.Flights++
		}
	}
	for i := range out.Trips {
		out.Trips[i].Cost = amounts(costs[i])
	}
	return out
}

// sameTrip reports whether a booking belongs to a trip already begun: the same place around the same
// days, or, for a booking that names no place, travel days inside the trip's.
func sameTrip(t Trip, b booking) bool {
	near := func(a, z, from, to time.Time, gap time.Duration) bool {
		return !from.After(z.Add(gap)) && !to.Before(a.Add(-gap))
	}
	known := !t.From.IsZero() && !b.from.IsZero()
	switch {
	case b.place != "" && t.Place != "" && !strings.EqualFold(b.place, t.Place):
		return false
	case known:
		return near(t.From, t.To, b.from, b.to, tripGap)
	case b.place == "" || t.Place == "":
		return false // no place and no days in common: nothing ties them together
	}
	return near(t.Booked, t.Booked, b.row.Date, b.row.Date, bookingGap)
}
