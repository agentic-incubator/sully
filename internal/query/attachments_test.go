package query

import (
	"slices"
	"strings"
	"testing"
)

func fileNames(hs []AttachmentHit) []string {
	out := make([]string, len(hs))
	for i, h := range hs {
		out[i] = h.Filename
	}
	return out
}

func TestAttachments(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	all, err := e.Attachments(ctx, AttachmentFilters{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataOnly(t, "attachments", all)
	// Seven one-off files and eight monthly invoices. Not the logo in a signature, and not the file in the
	// account that is turned off.
	if len(all) != 15 {
		t.Fatalf("%d attachments, want 15: %v", len(all), fileNames(all))
	}
	for _, h := range all {
		if h.Filename == "logo.png" || strings.Contains(h.Filename, "hidden") {
			t.Errorf("%s should not be listed", h.Filename)
		}
		if h.MessageID == 0 || h.Date.IsZero() || h.Kind == "" || h.Folder == "" || h.ClientLink == "" {
			t.Errorf("incomplete: %+v", h)
		}
	}
	// Newest first.
	if all[0].Filename != "itinerary.pdf" || all[1].Filename != "receipt-1042.pdf" {
		t.Errorf("newest first = %v", fileNames(all)[:3])
	}
	first := all[0]
	if first.Kind != "pdf" || first.MIMEType != "application/pdf" || first.Size != 60_000 || first.MessageID != mb.id("f1@contoso-air.example") ||
		first.From.Email != "no-reply@contoso-air.example" || first.Subject != "Your flight itinerary: SEA to LIS" ||
		first.Folder != "2026/12" || !first.Date.Equal(ago(4*hour)) || first.ThreadID == 0 {
		t.Errorf("itinerary.pdf = %+v", first)
	}

	check := func(name string, f AttachmentFilters, want ...string) {
		t.Helper()
		got, err := e.Attachments(ctx, f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		assertMetadataOnly(t, name, got)
		if !slices.Equal(fileNames(got), want) {
			t.Errorf("%s = %v, want %v", name, fileNames(got), want)
		}
	}
	check("part of a name", AttachmentFilters{Name: "LEASE"}, "lease-signed.pdf")
	check("a pattern", AttachmentFilters{Name: "*-signed.pdf"}, "lease-signed.pdf", "contract-signed.pdf")
	check("a kind", AttachmentFilters{Type: "document"}, "SOW-acme-2026.docx")
	check("an extension", AttachmentFilters{Type: ".docx"}, "SOW-acme-2026.docx")
	check("no pictures: the logo is inline", AttachmentFilters{Type: "image"})
	check("big files, biggest first", AttachmentFilters{MinSize: 200_000, Sort: "size"}, "lease-signed.pdf", "quote-v2.pdf")
	check("from a domain", AttachmentFilters{From: "*@acme.example"}, "contract-signed.pdf", "SOW-acme-2026.docx")
	check("from a person, by name", AttachmentFilters{From: "priya"}, "quote-v2.pdf")
	check("sent by Dana", AttachmentFilters{From: meGmail}, "lease-signed.pdf")
	check("in the last day", AttachmentFilters{Since: ago(day)}, "itinerary.pdf", "receipt-1042.pdf")
	check("a week of last month", AttachmentFilters{Since: ago(10 * day), Until: ago(4 * day)}, "lease-signed.pdf", "quote-v2.pdf")
	check("limit", AttachmentFilters{Type: "pdf", Limit: 2}, "itinerary.pdf", "receipt-1042.pdf")
	check("a name with LIKE characters in it", AttachmentFilters{Name: "100%_"})

	for _, kind := range []string{"pdf", "application/pdf"} {
		pdfs, err := e.Attachments(ctx, AttachmentFilters{Type: kind, Limit: 100})
		if err != nil || len(pdfs) != 14 {
			t.Errorf("type %q: %d files (%v), want 14", kind, len(pdfs), err)
		}
	}
	invoices, err := e.Attachments(ctx, AttachmentFilters{Name: "invoice-*.pdf", Limit: 100})
	if err != nil || len(invoices) != 8 {
		t.Errorf("invoice-*.pdf: %d files (%v), want 8", len(invoices), err)
	}
	if _, err := e.Attachments(ctx, AttachmentFilters{Sort: "name"}); err == nil {
		t.Error("an unknown sort should be an error")
	}
}
