package embedding

import (
	"context"
	"errors"
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

// Deterministic is a dependency-free development embedder. It is deliberately
// simple: production must use a real embedding model with the same configured
// vector dimension.
type Deterministic struct{ Dimensions int }

func (e Deterministic) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if e.Dimensions < 8 {
		return nil, errors.New("embedding dimensions must be at least 8")
	}
	result := make([][]float32, len(texts))
	for i, text := range texts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		vector := make([]float32, e.Dimensions)
		for _, token := range tokens(text) {
			h := fnv.New64a()
			_, _ = h.Write([]byte(token))
			sum := h.Sum64()
			index := int(sum % uint64(e.Dimensions))
			sign := float32(1)
			if sum&(1<<63) != 0 {
				sign = -1
			}
			vector[index] += sign
		}
		normalize(vector)
		result[i] = vector
	}
	return result, nil
}

func tokens(value string) []string {
	value = strings.ToLower(strings.TrimSpace(value))
	var result []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			result = append(result, string(word))
			word = word[:0]
		}
	}
	for _, r := range value {
		switch {
		case unicode.Is(unicode.Han, r):
			flush()
			result = append(result, string(r))
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			word = append(word, r)
		default:
			flush()
		}
	}
	flush()
	return result
}

func normalize(vector []float32) {
	var sum float64
	for _, value := range vector {
		sum += float64(value * value)
	}
	if sum == 0 {
		return
	}
	norm := float32(math.Sqrt(sum))
	for i := range vector {
		vector[i] /= norm
	}
}
