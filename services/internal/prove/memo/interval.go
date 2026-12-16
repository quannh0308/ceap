package memo

import (
	"math"
	"math/rand/v2"
	"slices"
)

const (
	Draws        = 10000
	Seed         = 7
	exactLimit   = 5000
	lowQuantile  = 0.025
	highQuantile = 0.975
)

// Rate is where a chance comes from: k outcomes in n examples, or a fixed chance when n is 0.
type Rate struct {
	K, N  int64
	Fixed float64
}

// Predict draws the count of outcomes in the treated records: a rate from Beta(k + 1, n - k + 1), then a binomial count of that rate.
func Predict(treated int64, r Rate, draws int, seed uint64) (mid, low, high float64) {
	rng := rand.New(rand.NewPCG(seed, seed))
	counts := make([]float64, draws)
	for i := range counts {
		p := r.Fixed
		if r.N > 0 {
			p = drawBeta(rng, float64(r.K+1), float64(r.N-r.K+1))
		}
		counts[i] = drawBinomial(rng, treated, p)
	}
	slices.Sort(counts)
	return float64(treated) * r.mean(), quantile(counts, lowQuantile), quantile(counts, highQuantile)
}

func (r Rate) mean() float64 {
	if r.N == 0 {
		return r.Fixed
	}
	return float64(r.K) / float64(r.N)
}

func quantile(sorted []float64, q float64) float64 {
	return sorted[int(math.Round(q*float64(len(sorted)-1)))]
}

func drawBinomial(rng *rand.Rand, n int64, p float64) float64 {
	if n > exactLimit {
		mean, sd := float64(n)*p, math.Sqrt(float64(n)*p*(1-p))
		return math.Max(0, math.Round(mean+sd*rng.NormFloat64()))
	}
	k := 0.0
	for range n {
		if rng.Float64() < p {
			k++
		}
	}
	return k
}

func drawBeta(rng *rand.Rand, a, b float64) float64 {
	x, y := drawGamma(rng, a), drawGamma(rng, b)
	return x / (x + y)
}

func drawGamma(rng *rand.Rand, shape float64) float64 {
	if shape < 1 {
		return drawGamma(rng, shape+1) * math.Pow(rng.Float64(), 1/shape)
	}
	d := shape - 1.0/3
	c := 1 / math.Sqrt(9*d)
	for {
		x := rng.NormFloat64()
		v := 1 + c*x
		if v <= 0 {
			continue
		}
		v = v * v * v
		if math.Log(rng.Float64()) < 0.5*x*x+d-d*v+d*math.Log(v) {
			return d * v
		}
	}
}
