package review

import (
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/guard"
)

// The review's amount check (checkAmounts) and the brief's (guard.Amounts) look alike and are two
// rules on purpose. This test pins where they part, so that nobody folds one into the other without
// seeing what would change:
//
//   - The brief compares by currency and value, because its allowed amounts come from mail, where one
//     amount is written many ways. The review compares the printed text, because every allowed amount
//     was printed by Go in one way, and anything else was written by the model.
//   - The brief leaves a number with no currency alone (counts, dates). The review also takes out a
//     bare price, an amount in words and a currency the brief does not know: in a review every amount
//     is the review's own business.
func TestTheReviewsAmountRuleIsNotTheBriefs(t *testing.T) {
	allowed := []string{"$1,899.99"}
	cases := []struct {
		name, in      string
		review, brief bool // does the rule take something out?
	}{
		{"the allowed amount as printed", "You spent $1,899.99 this year.", false, false},
		{"another amount", "You spent $9,999.00 this year.", true, true},
		{"the allowed amount written another way", "You spent USD 1899.99 this year.", true, false},
		{"the allowed amount with a minus sign", "A refund of -$1,899.99 came back.", false, false},
		{"a bare price", "It came to 4,200.50 in all.", true, false},
		{"an amount in words", "About nine thousand dollars went on travel.", true, false},
		{"a number and a currency word", "About 9,999 dollars went on travel.", true, false},
		{"a currency the brief does not check", "The fee was 99 kr a month.", true, false},
		{"a count is nobody's amount", "You bought 12 things from 3 shops.", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, byReview := checkAmounts(tc.in, allowed)
			_, byBrief := guard.Amounts(tc.in, allowed)
			if got := len(byReview) > 0; got != tc.review {
				t.Errorf("the review's rule took out %q, want something taken out: %v", byReview, tc.review)
			}
			if got := len(byBrief) > 0; got != tc.brief {
				t.Errorf("the brief's rule took out %q, want something taken out: %v", byBrief, tc.brief)
			}
		})
	}
	// Both say it the same way.
	cleaned, _ := checkAmounts("You spent $9,999.00.", nil)
	if !strings.Contains(cleaned, guard.AmountRemoved) || amountRemoved != guard.AmountRemoved {
		t.Errorf("the two rules word a removed amount differently: %q, %q", amountRemoved, guard.AmountRemoved)
	}
}
