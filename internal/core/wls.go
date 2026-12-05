package core

import "math"

// wls is a weighted least squares fit of y on the columns of x, the first a constant,
// with its heteroskedasticity-consistent covariance (HC3): the noise of a trip's
// consumption is anything but constant, and a trip of great leverage (the one motorway
// drive of a city car) would otherwise look surer than it is.
type wls struct {
	coef []float64
	cov  [][]float64 // HC3, of coef
}

// fitWLS fits y = x·coef with the weights w; false when the columns are not independent
// over the rows (a column constant beside the first, two columns alike).
func fitWLS(x [][]float64, y, w []float64) (wls, bool) {
	k := len(x[0])
	a := make([][]float64, k)
	for i := range a {
		a[i] = make([]float64, k)
	}
	xty := make([]float64, k)
	for r, row := range x {
		for i := range k {
			xty[i] += w[r] * row[i] * y[r]
			for j := range k {
				a[i][j] += w[r] * row[i] * row[j]
			}
		}
	}
	l, ok := cholesky(a)
	if !ok {
		return wls{}, false
	}
	coef := cholSolve(l, xty)
	inv := make([][]float64, k)
	for i := range k {
		e := make([]float64, k)
		e[i] = 1
		inv[i] = cholSolve(l, e) // a column of a⁻¹, which is symmetric: a row too
	}
	meat := make([][]float64, k)
	for i := range meat {
		meat[i] = make([]float64, k)
	}
	for r, row := range x {
		e := y[r] - dot(row, coef)
		h := w[r] * dot(row, mulVec(inv, row)) // the row's leverage
		// A row of leverage 1 fixes its own fit: its residual says nothing of its noise.
		s := w[r] * e / math.Max(1-h, 1e-6)
		for i := range k {
			for j := range k {
				meat[i][j] += s * s * row[i] * row[j]
			}
		}
	}
	return wls{coef: coef, cov: mulMat(mulMat(inv, meat), inv)}, true
}

// cholesky returns the lower triangle l of a = l·lᵀ, a symmetric; false when a is not
// positive definite, to a tolerance relative to its diagonal.
func cholesky(a [][]float64) ([][]float64, bool) {
	k := len(a)
	l := make([][]float64, k)
	for i := range l {
		l[i] = make([]float64, k)
	}
	for j := range k {
		s := a[j][j]
		for m := range j {
			s -= l[j][m] * l[j][m]
		}
		if s <= 1e-10*math.Max(a[j][j], 1e-300) {
			return nil, false
		}
		l[j][j] = math.Sqrt(s)
		for i := j + 1; i < k; i++ {
			s := a[i][j]
			for m := range j {
				s -= l[i][m] * l[j][m]
			}
			l[i][j] = s / l[j][j]
		}
	}
	return l, true
}

// cholSolve solves l·lᵀ·x = b.
func cholSolve(l [][]float64, b []float64) []float64 {
	k := len(l)
	z := make([]float64, k)
	for i := range k {
		s := b[i]
		for m := range i {
			s -= l[i][m] * z[m]
		}
		z[i] = s / l[i][i]
	}
	x := make([]float64, k)
	for i := k - 1; i >= 0; i-- {
		s := z[i]
		for m := i + 1; m < k; m++ {
			s -= l[m][i] * x[m]
		}
		x[i] = s / l[i][i]
	}
	return x
}

func dot(a, b []float64) float64 {
	s := 0.0
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

func mulVec(m [][]float64, v []float64) []float64 {
	out := make([]float64, len(m))
	for i, row := range m {
		out[i] = dot(row, v)
	}
	return out
}

func mulMat(a, b [][]float64) [][]float64 {
	out := make([][]float64, len(a))
	for i := range a {
		out[i] = make([]float64, len(b[0]))
		for j := range b[0] {
			for m := range b {
				out[i][j] += a[i][m] * b[m][j]
			}
		}
	}
	return out
}

// quadForm is gᵀ·m·g.
func quadForm(m [][]float64, g []float64) float64 { return dot(g, mulVec(m, g)) }
