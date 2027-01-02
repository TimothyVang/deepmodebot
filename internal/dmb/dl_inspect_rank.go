package dmb

import (
	"math"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Form the smaller Gram matrix, using rows for wide inputs and columns for tall ones.
func dlGram(tensor DlTensor, n int) []float64 {
	rows := tensor.Shape[0]
	cols := tensor.Shape[1]
	width := max(rows, cols)
	var stride int
	if rows <= cols {
		stride = 1
	} else {
		stride = cols
	}
	var offset int
	if rows <= cols {
		offset = cols
	} else {
		offset = 1
	}
	g := rt.Filled[float64](n*n, 0.0)
	for i := range n {
		for j := i; j < n; j++ {
			var sum float64
			for k := range width {
				sum += float64(tensor.Data[i*offset+k*stride]) * float64(tensor.Data[j*offset+k*stride])
			}
			g[i*n+j] = sum
			g[j*n+i] = sum
		}
	}
	return g
}

func dlJacobi(g *[]float64, n int, p, q int) {
	apq := (*g)[p*n+q]
	app := (*g)[p*n+p]
	aqq := (*g)[q*n+q]
	tau := (aqq - app) / (2.0 * apq)
	magnitude := 1.0 / (math.Abs(tau) + math.Sqrt(1.0+tau*tau))
	var tangent float64
	if tau >= 0.0 {
		tangent = magnitude
	} else {
		tangent = -magnitude
	}
	cosine := 1.0 / math.Sqrt(1.0+tangent*tangent)
	sine := tangent * cosine
	(*g)[p*n+p] = app - tangent*apq
	(*g)[q*n+q] = aqq + tangent*apq
	(*g)[p*n+q] = 0.0
	(*g)[q*n+p] = 0.0
	for k := range n {
		if k == p || k == q {
			continue
		}
		x := (*g)[k*n+p]
		y := (*g)[k*n+q]
		a := cosine*x - sine*y
		b := sine*x + cosine*y
		(*g)[k*n+p] = a
		(*g)[p*n+k] = a
		(*g)[k*n+q] = b
		(*g)[q*n+k] = b
	}
}

func dlJacobiSweep(g *[]float64, n int) float64 {
	var largest float64
	for p := range n {
		for q := p + 1; q < n; q++ {
			off := math.Abs((*g)[p*n+q])
			if off > largest {
				largest = off
			}
			if off < 1e-14 {
				continue
			}
			dlJacobi(g, n, p, q)
		}
	}
	return largest
}

func dlSpectrum(tensor DlTensor, topK *int) ([]float64, error) {
	if len(tensor.Shape) != 2 {
		return nil, UsageError{Message: "spectrum requires 2D tensor, got " + dlShapeText(tensor.Shape)}
	}
	n := min(tensor.Shape[0], tensor.Shape[1])
	if n == 0 {
		return []float64{}, nil
	}
	g := dlGram(tensor, n)
	for range 64 {
		largest := dlJacobiSweep(&g, n)
		if largest < 1e-12 {
			break
		}
	}
	var values []float64
	for i := range n {
		diag := g[i*n+i]
		var v float64
		if diag > 0.0 {
			v = math.Sqrt(diag)
		} else {
			v = 0.0
		}
		values = append(values, v)
	}
	slices.SortStableFunc(values, dlDescending)
	if topK != nil && *topK < len(values) {
		values = values[:min(*topK, len(values))]
	}
	return values, nil
}

func dlDescending(a, b float64) int {
	if a > b {
		return -1
	}
	if a < b {
		return 1
	}
	return 0
}

func dlEffRank(tensor DlTensor) (float64, error) {
	spectrum, err := dlSpectrum(tensor, nil)
	if err != nil {
		return 0, err
	}
	var sum2 float64
	var sum4 float64
	for _, value := range spectrum {
		square := value * value
		sum2 += square
		sum4 += square * square
	}
	var v float64
	if sum4 > 1e-30 {
		v = sum4
	} else {
		v = 1e-30
	}
	return sum2 * sum2 / v, nil
}
