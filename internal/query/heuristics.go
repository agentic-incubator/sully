package query

import (
	"strings"
	"unicode"
)

// This file holds every guess sully makes from a subject line or a sender's address: is this a receipt,
// a security notice, a booking, a delivery, a machine? They are cheap first passes over metadata, in
// English only for now. They decide what a brief looks at, never what happens to a message.

// A signal is a set of words and phrases. A subject matches when one of them begins at the start of a
// word: "order" matches "order" and "orders" but not "border". Hyphens and punctuation count as
// spaces, so "sign-in" is written "sign in". A sender matches when the part of the address before the
// "@" has one of the sender words as a whole word ("billing" in "billing@" or "no-reply.billing@").
type signal struct {
	subject []string
	sender  []string
}

var (
	// receiptSignal: something was paid, ordered, renewed or refunded.
	receiptSignal = signal{
		subject: []string{"receipt", "invoice", "order", "payment", "renewal", "subscription", "refund", "purchase"},
		sender:  []string{"billing", "receipt", "receipts", "invoice", "invoices", "orders", "payments"},
	}
	// securitySignal: someone signed in, a password changed, a code was sent.
	securitySignal = signal{
		subject: []string{
			"sign in", "signin", "signed in", "login", "log in", "logged in", "new device", "new browser",
			"password reset", "reset your password", "password change", "password was changed", "password has been changed",
			"verification code", "security code", "security alert", "access code", "authentication code", "one time code", "one time pass", "passcode",
			"two factor", "two step", "2 step", "2fa", "unusual activity", "suspicious", "verify your", "confirm your email",
			"account recovery", "recovery code",
		},
		sender: []string{"security"},
	}
	// travelSignal: flights, hotels, cars, tickets.
	travelSignal = signal{
		subject: []string{
			"flight", "itinerary", "boarding pass", "booking", "reservation", "check in", "hotel", "e ticket", "eticket",
			"your trip", "your stay", "car rental", "rental car", "train ticket",
		},
		sender: []string{"reservations", "reservation", "bookings", "booking", "itinerary", "travel"},
	}
	// deliverySignal: parcels on the move, and returns.
	deliverySignal = signal{
		subject: []string{
			"shipped", "shipping", "shipment", "delivery", "delivered", "tracking", "package", "parcel", "dispatched",
			"on its way", "arriving", "return label", "your return",
		},
		sender: []string{"shipping", "shipment", "tracking", "delivery", "deliveries"},
	}
)

// automatedSenders are words in the part of an address before the "@" that say a machine wrote the
// mail, even when it carries no list or auto-submitted header.
var automatedSenders = []string{
	"noreply", "donotreply", "mailerdaemon", "postmaster", "bounce", "bounces", "notification", "notifications",
	"notify", "alert", "alerts", "automated", "mailer", "daemon",
}

// words lowercases s and returns it as words separated and surrounded by single spaces, with
// everything that is not a letter or a digit turned into a space: " your order 1042 receipt ".
func words(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte(' ')
	space := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}

// localPart returns the part of an address before the "@".
func localPart(email string) string {
	if i := strings.LastIndex(email, "@"); i >= 0 {
		return email[:i]
	}
	return email
}

func (s signal) matchSubject(subject string) bool {
	w := words(subject)
	for _, phrase := range s.subject {
		if strings.Contains(w, " "+phrase) {
			return true
		}
	}
	return false
}

func (s signal) matchSender(email string) bool {
	w := words(localPart(email))
	for _, word := range s.sender {
		if strings.Contains(w, " "+word+" ") {
			return true
		}
	}
	return false
}

func (s signal) match(subject, fromEmail string) bool {
	return s.matchSubject(subject) || s.matchSender(fromEmail)
}

// fts returns the signal's subject phrases as an FTS5 expression over the subject column, so the same
// word list can count matching mail per sender inside SQLite.
func (s signal) fts() string {
	parts := make([]string, len(s.subject))
	for i, phrase := range s.subject {
		parts[i] = `"` + phrase + `"*`
	}
	return `subject : (` + strings.Join(parts, " OR ") + `)`
}

// looksAutomated reports whether an address is one people do not write from: no-reply@, notifications@,
// mailer-daemon@ and the like.
func looksAutomated(email string) bool {
	local := strings.ToLower(localPart(email))
	// "no-reply", "no_reply" and "do.not.reply" are the same word written three ways.
	joined := strings.NewReplacer("-", "", "_", "", ".", "", "+", "").Replace(local)
	if strings.Contains(joined, "noreply") || strings.Contains(joined, "donotreply") {
		return true
	}
	w := words(local)
	for _, word := range automatedSenders {
		if strings.Contains(w, " "+word+" ") {
			return true
		}
	}
	return false
}

// File kinds, for "attachments by type".
type fileKind struct {
	name       string
	extensions []string // lowercase, with the dot
	mimes      []string // a full type, or a prefix ending in "/"
}

var fileKinds = []fileKind{
	{"pdf", []string{".pdf"}, []string{"application/pdf"}},
	{"image", []string{".png", ".jpg", ".jpeg", ".gif", ".heic", ".webp", ".bmp", ".tif", ".tiff", ".svg"}, []string{"image/"}},
	{"document", []string{".doc", ".docx", ".odt", ".rtf", ".txt", ".md", ".pages"}, []string{
		"application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.oasis.opendocument.text", "application/rtf", "text/plain", "text/rtf", "text/markdown"}},
	{"spreadsheet", []string{".xls", ".xlsx", ".csv", ".ods", ".numbers"}, []string{
		"application/vnd.ms-excel", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.oasis.opendocument.spreadsheet", "text/csv"}},
	{"presentation", []string{".ppt", ".pptx", ".odp", ".key"}, []string{
		"application/vnd.ms-powerpoint", "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"application/vnd.oasis.opendocument.presentation"}},
	{"archive", []string{".zip", ".tar", ".gz", ".tgz", ".7z", ".rar"}, []string{
		"application/zip", "application/gzip", "application/x-tar", "application/x-7z-compressed", "application/vnd.rar"}},
	{"calendar", []string{".ics"}, []string{"text/calendar"}},
	{"audio", []string{".mp3", ".m4a", ".wav", ".ogg", ".flac"}, []string{"audio/"}},
	{"video", []string{".mp4", ".mov", ".mkv", ".avi", ".webm"}, []string{"video/"}},
}

// kindOther is the kind of a file that fits none of the above.
const kindOther = "other"

// extensionOf returns a file name's extension, lowercase, with the dot ("" when it has none).
func extensionOf(filename string) string {
	name := strings.ToLower(strings.TrimSpace(filename))
	if i := strings.LastIndex(name, "."); i > 0 && i < len(name)-1 {
		return name[i:]
	}
	return ""
}

// fileKindOf names the kind of an attachment: pdf, image, document, spreadsheet, presentation,
// archive, calendar, audio, video or other. The file name's extension decides; the MIME type is used
// when the extension says nothing (mail programs often send "application/octet-stream").
func fileKindOf(filename, mime string) string {
	if ext := extensionOf(filename); ext != "" {
		for _, k := range fileKinds {
			for _, e := range k.extensions {
				if e == ext {
					return k.name
				}
			}
		}
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	if i := strings.Index(mime, ";"); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	for _, k := range fileKinds {
		for _, m := range k.mimes {
			if mime == m || (strings.HasSuffix(m, "/") && strings.HasPrefix(mime, m)) {
				return k.name
			}
		}
	}
	return kindOther
}

// fileTypeMatcher turns what a person asked for into a test on an attachment: a kind ("pdf", "image",
// "spreadsheet"), an extension (".docx" or "docx") or a MIME type ("application/pdf", "image/").
func fileTypeMatcher(want string) func(filename, mime string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return func(string, string) bool { return true }
	}
	if want == kindOther {
		return func(filename, mime string) bool { return fileKindOf(filename, mime) == kindOther }
	}
	for _, k := range fileKinds {
		if k.name == want || k.name+"s" == want {
			return func(filename, mime string) bool { return fileKindOf(filename, mime) == k.name }
		}
	}
	if strings.Contains(want, "/") {
		return func(_, mime string) bool {
			mime = strings.ToLower(mime)
			return mime == want || (strings.HasSuffix(want, "/") && strings.HasPrefix(mime, want))
		}
	}
	ext := "." + strings.TrimPrefix(want, ".")
	return func(filename, _ string) bool { return extensionOf(filename) == ext }
}

// Cadence labels.
const (
	CadenceDaily     = "daily"
	CadenceWeekly    = "weekly"
	CadenceMonthly   = "monthly"
	CadenceYearly    = "yearly"
	CadenceIrregular = "irregular"
)

// cadenceOf names how often a sender writes, from the usual gap between their mails: near 1 day, near
// 7, near 30 or near 365. Anything else, or a sender with a single mail, is irregular.
func cadenceOf(medianGapDays float64, count int) string {
	switch gap := medianGapDays; {
	case count < 2 || gap <= 0:
		return CadenceIrregular
	case gap >= 0.5 && gap <= 1.5:
		return CadenceDaily
	case gap >= 5 && gap <= 9:
		return CadenceWeekly
	case gap >= 26 && gap <= 35:
		return CadenceMonthly
	case gap >= 330 && gap <= 400:
		return CadenceYearly
	default:
		return CadenceIrregular
	}
}

// unsubscribeLink reads a List-Unsubscribe header ("<https://...>, <mailto:...>") and returns the link
// to offer: the web link when there is one, else the mailto. Anything that is not http, https or mailto
// is ignored. The header is written by the sender, so the result is only ever shown, never opened by sully.
func unsubscribeLink(header string) string {
	var mailto string
	rest := header
	for {
		start := strings.Index(rest, "<")
		if start < 0 {
			break
		}
		end := strings.Index(rest[start:], ">")
		if end < 0 {
			break
		}
		link := strings.TrimSpace(rest[start+1 : start+end])
		rest = rest[start+end+1:]
		lower := strings.ToLower(link)
		if strings.ContainsAny(link, " \t\r\n\"<>") {
			continue
		}
		switch {
		case strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://"):
			return link
		case strings.HasPrefix(lower, "mailto:") && mailto == "":
			mailto = link
		}
	}
	return mailto
}
