package query

import "testing"

// Every subject and address here is made up.

func TestSignals(t *testing.T) {
	cases := []struct {
		subject, from string
		receipt       bool
		security      bool
		travel        bool
		delivery      bool
	}{
		{subject: "Your order #1042 receipt", from: "orders@fablebooks.example", receipt: true},
		{subject: "Invoice 2217 from Northwind", from: "accounts@northwind.example", receipt: true},
		{subject: "Payment received, thank you", from: "hello@streamco.example", receipt: true},
		{subject: "Your subscription renews soon", from: "hello@streamco.example", receipt: true},
		{subject: "Refund issued for booking ABC123", from: "no-reply@contoso-air.example", receipt: true, travel: true},
		{subject: "A statement is ready", from: "billing@northwind-internet.example", receipt: true},
		{subject: "Crossing the border next week", from: "sam@acme.example"},
		{subject: "Reorder the paint?", from: "priya@northwind.example"},

		{subject: "New sign-in to your account", from: "account@contoso.example", security: true},
		{subject: "Your verification code", from: "account@contoso.example", security: true},
		{subject: "Password reset requested", from: "no-reply@accounts.example.com", security: true},
		{subject: "Your password was changed", from: "account@contoso.example", security: true},
		{subject: "Two-factor authentication is now on", from: "account@contoso.example", security: true},
		{subject: "Hello", from: "security@contoso.example", security: true},
		{subject: "Design review", from: "sam@acme.example"},
		{subject: "Catalogue of blogging tools", from: "sam@acme.example"},

		{subject: "Your flight itinerary: SEA to LIS", from: "no-reply@contoso-air.example", travel: true},
		{subject: "Your hotel reservation is confirmed", from: "stay@tailspin-hotels.example", travel: true},
		{subject: "Check-in opens tomorrow", from: "no-reply@contoso-air.example", travel: true},
		{subject: "Welcome aboard", from: "reservations@tailspin-hotels.example", travel: true},

		{subject: "Your order has shipped", from: "noreply@fabrikam.example", receipt: true, delivery: true},
		{subject: "Out for delivery: your package arrives today", from: "updates@northwind-parcel.example", delivery: true},
		{subject: "It is on its way", from: "updates@northwind-parcel.example", delivery: true},
		{subject: "Hello", from: "tracking@northwind-parcel.example", delivery: true},
		{subject: "Membership news", from: "news@climate.example"},
	}
	for _, c := range cases {
		got := [4]bool{
			receiptSignal.match(c.subject, c.from), securitySignal.match(c.subject, c.from),
			travelSignal.match(c.subject, c.from), deliverySignal.match(c.subject, c.from),
		}
		want := [4]bool{c.receipt, c.security, c.travel, c.delivery}
		if got != want {
			t.Errorf("%q from %s: receipt, security, travel, delivery = %v, want %v", c.subject, c.from, got, want)
		}
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string]string{
		"Your order #1042 receipt": " your order 1042 receipt ",
		"  Sign-in:  NEW device!":  " sign in new device ",
		"":                         " ",
		"---":                      " ",
		"Tomás":                    " tomás ",
	} {
		if got := words(in); got != want {
			t.Errorf("words(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLooksAutomated(t *testing.T) {
	for email, want := range map[string]bool{
		"noreply@fabrikam.example":             true,
		"no-reply@contoso-air.example":         true,
		"No_Reply@contoso-air.example":         true,
		"do.not.reply@tailspin.example":        true,
		"donotreply+123@tailspin.example":      true,
		"notifications@contoso.example":        true,
		"mailer-daemon@example.com":            true,
		"postmaster@example.com":               true,
		"shop.alerts@fabrikam.example":         true,
		"bounce-778@shop.example":              true,
		"sam@acme.example":                     false,
		"priya@northwind.example":              false,
		"office@litware.example":               false,
		"noreen@acme.example":                  false,
		"albert@notifications.example":         false,
		"billing@northwind-internet.example":   false, // a receipt sender, but that is another question
		"":                                     false,
		"not an address":                       false,
		"notifyme.dana@example.com":            false,
		"alerting-team-lead@contoso.example":   false,
		"dana.reyes@contoso.example":           false,
		"reservations@tailspin-hotels.example": false,
	} {
		if got := looksAutomated(email); got != want {
			t.Errorf("looksAutomated(%q) = %v, want %v", email, got, want)
		}
	}
}

func TestFileKindOf(t *testing.T) {
	cases := []struct{ name, mime, want string }{
		{"quote-v2.pdf", "application/pdf", "pdf"},
		{"SCAN.PDF", "application/octet-stream", "pdf"},
		{"statement", "application/pdf", "pdf"},
		{"photo.JPG", "", "image"},
		{"noname", "image/heic", "image"},
		{"SOW-acme-2026.docx", "application/octet-stream", "document"},
		{"budget.xlsx", "", "spreadsheet"},
		{"export.csv", "text/csv", "spreadsheet"},
		{"deck.pptx", "", "presentation"},
		{"photos.zip", "application/zip", "archive"},
		{"invite.ics", "text/calendar; charset=utf-8", "calendar"},
		{"memo.m4a", "", "audio"},
		{"clip", "video/mp4", "video"},
		{"winmail.dat", "application/ms-tnef", "other"},
		{"", "", "other"},
		{".hidden", "", "other"},
		{"ends-with-dot.", "", "other"},
	}
	for _, c := range cases {
		if got := fileKindOf(c.name, c.mime); got != c.want {
			t.Errorf("fileKindOf(%q, %q) = %q, want %q", c.name, c.mime, got, c.want)
		}
	}
}

func TestFileTypeMatcher(t *testing.T) {
	cases := []struct {
		want, name, mime string
		match            bool
	}{
		{"", "anything.bin", "", true},
		{"pdf", "quote-v2.pdf", "", true},
		{"PDF", "quote-v2.pdf", "", true},
		{"pdfs", "quote-v2.pdf", "", true},
		{"pdf", "quote-v2.docx", "", false},
		{"image", "photo.png", "", true},
		{"images", "scan", "image/tiff", true},
		{"spreadsheet", "budget.xlsx", "", true},
		{"spreadsheet", "budget.pdf", "", false},
		{"docx", "SOW-acme-2026.docx", "", true},
		{".docx", "SOW-acme-2026.DOCX", "", true},
		{"docx", "notes.doc", "", false},
		{"application/pdf", "statement", "Application/PDF", true},
		{"application/pdf", "statement.pdf", "application/octet-stream", false},
		{"image/", "scan", "image/tiff", true},
		{"other", "winmail.dat", "", true},
		{"other", "quote-v2.pdf", "", false},
	}
	for _, c := range cases {
		if got := fileTypeMatcher(c.want)(c.name, c.mime); got != c.match {
			t.Errorf("fileTypeMatcher(%q)(%q, %q) = %v, want %v", c.want, c.name, c.mime, got, c.match)
		}
	}
}

func TestCadenceOf(t *testing.T) {
	cases := []struct {
		gap   float64
		count int
		want  string
	}{
		{1, 30, CadenceDaily}, {0.9, 5, CadenceDaily}, {7, 12, CadenceWeekly}, {6.5, 3, CadenceWeekly},
		{30, 8, CadenceMonthly}, {28, 4, CadenceMonthly}, {31, 2, CadenceMonthly},
		{365, 2, CadenceYearly}, {352, 3, CadenceYearly},
		{0.04, 2, CadenceIrregular}, {3, 9, CadenceIrregular}, {14, 6, CadenceIrregular}, {90, 4, CadenceIrregular},
		{800, 2, CadenceIrregular}, {30, 1, CadenceIrregular}, {0, 5, CadenceIrregular},
	}
	for _, c := range cases {
		if got := cadenceOf(c.gap, c.count); got != c.want {
			t.Errorf("cadenceOf(%v, %d) = %q, want %q", c.gap, c.count, got, c.want)
		}
	}
}

func TestUnsubscribeLink(t *testing.T) {
	for header, want := range map[string]string{
		"<https://godigest.example/unsubscribe?u=123>, <mailto:unsubscribe@godigest.example>": "https://godigest.example/unsubscribe?u=123",
		"<mailto:unsubscribe@godigest.example>, <https://godigest.example/unsubscribe?u=123>": "https://godigest.example/unsubscribe?u=123",
		"<mailto:leave@climate.example?subject=unsubscribe>":                                  "mailto:leave@climate.example?subject=unsubscribe",
		"<HTTP://shop.example/unsub>":                                                         "HTTP://shop.example/unsub",
		"":                                                                                    "",
		"https://shop.example/unsub":                                                          "", // not in angle brackets: not a valid header
		"<javascript:alert(1)>":                                                               "",
		"<file:///etc/hosts>, <mailto:leave@climate.example>":                                 "mailto:leave@climate.example",
		"<https://shop.example/a b>":                                                          "",
		"<https://shop.example/unsub":                                                         "",
		"<<https://shop.example/unsub>>":                                                      "",
	} {
		if got := unsubscribeLink(header); got != want {
			t.Errorf("unsubscribeLink(%q) = %q, want %q", header, got, want)
		}
	}
}
