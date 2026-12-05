package embed

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestQuantize(t *testing.T) {
	q, norm := Quantize([]float32{3, 4})
	// (3,4) has length 5: 0.6 and 0.8, times 127 = 76.2 and 101.6.
	if q[0] != 76 || q[1] != 102 {
		t.Errorf("Quantize(3,4) = %v, want [76 102]", q)
	}
	if want := math.Sqrt(76*76 + 102*102); norm != want {
		t.Errorf("norm = %v, want %v (the length of the int8 vector)", norm, want)
	}

	q, norm = Quantize([]float32{0, -2, 0})
	if q[0] != 0 || q[1] != -127 || q[2] != 0 || norm != 127 {
		t.Errorf("Quantize(0,-2,0) = %v norm %v, want [0 -127 0] norm 127", q, norm)
	}

	for _, zero := range [][]float32{nil, {}, {0, 0, 0}, {float32(math.NaN()), 1}, {float32(math.Inf(1)), 1}} {
		q, norm := Quantize(zero)
		if norm != 0 || len(q) != len(zero) {
			t.Errorf("Quantize(%v) = %v norm %v, want zeros and norm 0", zero, q, norm)
		}
		for _, x := range q {
			if x != 0 {
				t.Errorf("Quantize(%v) = %v, want zeros", zero, q)
			}
		}
	}

	// The input's own length does not matter: only its direction is kept.
	a, na := Quantize([]float32{0.1, 0.2, -0.3})
	b, nb := Quantize([]float32{10, 20, -30})
	if na != nb || a[0] != b[0] || a[1] != b[1] || a[2] != b[2] {
		t.Errorf("scaling the input changed the result: %v/%v vs %v/%v", a, na, b, nb)
	}
}

func TestCosine(t *testing.T) {
	a, na := Quantize([]float32{1, 0, 0})
	b, nb := Quantize([]float32{0, 1, 0})
	c, nc := Quantize([]float32{-1, 0, 0})
	if got := Cosine(a, a, na, na); math.Abs(got-1) > 1e-12 {
		t.Errorf("a vector with itself = %v, want 1", got)
	}
	if got := Cosine(a, b, na, nb); got != 0 {
		t.Errorf("unrelated vectors = %v, want 0", got)
	}
	if got := Cosine(a, c, na, nc); math.Abs(got+1) > 1e-12 {
		t.Errorf("opposite vectors = %v, want -1", got)
	}
	if got := Cosine(a, []int8{1, 2}, na, 2); got != 0 {
		t.Errorf("different sizes = %v, want 0", got)
	}
	if got := Cosine(a, make([]int8, 3), na, 0); got != 0 {
		t.Errorf("a zero vector = %v, want 0", got)
	}
	if got := Cosine(nil, nil, 1, 1); got != 0 {
		t.Errorf("empty vectors = %v, want 0", got)
	}
}

func floatCosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	return dot / math.Sqrt(na*nb)
}

func randomVector(rng *rand.Rand, dims int) []float32 {
	v := make([]float32, dims)
	for i := range v {
		v[i] = float32(rng.NormFloat64())
	}
	return v
}

// The index keeps one byte per number instead of four. This measures what that costs: over many random
// pairs of 768-number vectors, from unrelated to nearly the same, how far the cosine of the int8 copies
// is from the cosine of the originals.
func TestQuantizedCosineTracksFloat(t *testing.T) {
	const dims, pairs, tolerance = 768, 4000, 0.02
	rng := rand.New(rand.NewPCG(2026, 12)) //nolint:gosec // seeded on purpose: the test must repeat exactly
	var worst, sum float64
	for i := range pairs {
		a := randomVector(rng, dims)
		noise := randomVector(rng, dims)
		mix := float32(i%21) / 20 // 0 = unrelated ... 1 = the same direction
		b := make([]float32, dims)
		for j := range b {
			b[j] = mix*a[j] + (1-mix)*noise[j]
		}
		if i%2 == 1 { // and the opposite direction half the time
			for j := range b {
				b[j] = -b[j]
			}
		}
		qa, na := Quantize(a)
		qb, nb := Quantize(b)
		diff := math.Abs(Cosine(qa, qb, na, nb) - floatCosine(a, b))
		sum += diff
		worst = max(worst, diff)
	}
	t.Logf("768 dims, %d pairs: max cosine error %.5f, mean %.5f", pairs, worst, sum/pairs)
	if worst > tolerance {
		t.Errorf("max cosine error %.5f is over %.2f", worst, tolerance)
	}
}

// A ranking made from the int8 copies should agree with the float ranking where it matters: the true
// nearest neighbour is found.
func TestQuantizedRankingKeepsNearestNeighbour(t *testing.T) {
	const dims, docs, queries = 768, 300, 50
	rng := rand.New(rand.NewPCG(5, 12)) //nolint:gosec // seeded on purpose: the test must repeat exactly
	corpus := make([][]float32, docs)
	qcorpus := make([][]int8, docs)
	norms := make([]float64, docs)
	for i := range corpus {
		corpus[i] = randomVector(rng, dims)
		qcorpus[i], norms[i] = Quantize(corpus[i])
	}
	agree := 0
	for range queries {
		target := rng.IntN(docs)
		query := randomVector(rng, dims)
		for j := range query { // a query that leans towards one document
			query[j] = 0.3*query[j] + 0.7*corpus[target][j]
		}
		qq, qn := Quantize(query)
		bestF, bestQ := -1, -1
		var scoreF, scoreQ float64 = -2, -2
		for i := range corpus {
			if s := floatCosine(query, corpus[i]); s > scoreF {
				bestF, scoreF = i, s
			}
			if s := Cosine(qq, qcorpus[i], qn, norms[i]); s > scoreQ {
				bestQ, scoreQ = i, s
			}
		}
		if bestF == bestQ && bestF == target {
			agree++
		}
	}
	if agree != queries {
		t.Errorf("the int8 ranking found the nearest document for %d of %d queries", agree, queries)
	}
}
