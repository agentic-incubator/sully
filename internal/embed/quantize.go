package embed

import "math"

// Quantize turns a model's vector into what the index stores: one signed byte per number. The vector
// is first scaled to length 1 (L2-normalised), then each number is multiplied by 127, rounded and kept
// within -127..127. norm is the length of the int8 vector, which rounding leaves a little off 127;
// Cosine needs it. A vector of zeros gives zeros and norm 0.
//
// This is the fixed-scale scheme: it needs no calibration set, so it works from the first mail. It is a
// quarter of the size of float32 and, on 768 numbers, moves a cosine by about a hundredth at most (see
// TestQuantizedCosineTracksFloat).
func Quantize(v []float32) (q []int8, norm float64) {
	q = make([]int8, len(v))
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
		return q, 0
	}
	scale := 127 / math.Sqrt(sum)
	var squares int64
	for i, x := range v {
		r := math.Round(float64(x) * scale)
		r = max(-127, min(127, r))
		q[i] = int8(r)
		squares += int64(r) * int64(r)
	}
	return q, math.Sqrt(float64(squares))
}

// Cosine is the cosine similarity of two int8 vectors whose lengths (from Quantize) are na and nb: 1
// for the same direction, 0 for unrelated, -1 for opposite. Vectors of different sizes, or a zero
// vector, give 0.
func Cosine(a, b []int8, na, nb float64) float64 {
	if len(a) != len(b) || len(a) == 0 || na == 0 || nb == 0 {
		return 0
	}
	var dot int64
	for i, x := range a {
		dot += int64(x) * int64(b[i])
	}
	return float64(dot) / (na * nb)
}
