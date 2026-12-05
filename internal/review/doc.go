// Package review finds what a person paid for in their mail and writes the annual review.
//
// The model reads; Go adds up. A local model reads one receipt-like mail at a time and fills in one
// small row per purchase, refund, subscription charge or booking. Go then checks every row against the
// text it read (an amount that is not in the mail as digits is thrown away), removes duplicates, and
// computes every total, table and list. The model is asked again only for the short sentences around
// the numbers, and any amount it writes that Go did not compute is removed.
//
// Nothing here writes mail text to disk: bodies are read from the mail client's copy into memory,
// handed to the model wrapped as untrusted data, and dropped. The index keeps the derived rows only.
package review
