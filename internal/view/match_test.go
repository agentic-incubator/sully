package view

import "testing"

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, text string
		want          bool
	}{
		{"boss@example.com", "boss@example.com", true},
		{"boss@example.com", "Boss@Example.com", true},
		{"boss@example.com", "notboss@example.com", false},
		{"boss@example.com", "boss@example.com.evil.example", false},
		{"*@school.example.org", "teacher@school.example.org", true},
		{"*@school.example.org", "teacher@SCHOOL.example.org", true},
		{"*@school.example.org", "teacher@school.example.org.evil.example", false},
		{"*@school.example.org", "teacher@other.example.org", false},
		{"*@*.example.org", "a@lists.example.org", true},
		{"*@*.example.org", "a@example.org", false},
		{"billing@*", "billing@acme.example", true},
		{"*invoice*", "Your Invoice 2291 is ready", true},
		{"*invoice*", "Receipt", false},
		{"*", "anything at all", true},
		{"*", "", true},
		{"a*a", "a", false},
		{"a*a", "aa", true},
		{"a*b*c", "a-b-c", true},
		{"a*b*c", "a-c-b", false},
		// Brackets and question marks are plain characters, not wildcards.
		{"[Gmail]/Sent Mail", "[Gmail]/Sent Mail", true},
		{"[Gmail]/Sent Mail", "G/Sent Mail", false},
		{"[list] *", "[list] weekly digest", true},
		{"[list] *", "l weekly digest", false},
		{"why?", "why?", true},
		{"why?", "whyx", false},
		{" Receipts ", "receipts", true},
	}
	for _, tc := range cases {
		if got := Match(tc.pattern, tc.text); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.pattern, tc.text, got, tc.want)
		}
	}
}
