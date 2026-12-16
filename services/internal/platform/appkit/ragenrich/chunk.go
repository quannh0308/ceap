package ragenrich

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

const (
	wordsPerFourTokens = 3
	tokensPerWordGroup = 4
	hashLength         = 32
)

type Chunk struct {
	Offset int
	Text   string
}

type word struct {
	start, end int
}

func ChunkText(text string, maxTokens, overlapTokens int) []Chunk {
	words := splitWords(text)
	if len(words) == 0 {
		return nil
	}
	size := max(1, maxTokens*wordsPerFourTokens/tokensPerWordGroup)
	step := max(1, size-overlapTokens*wordsPerFourTokens/tokensPerWordGroup)
	var out []Chunk
	for start := 0; start < len(words); start += step {
		end := min(start+size, len(words))
		out = append(out, Chunk{Offset: words[start].start, Text: text[words[start].start:words[end-1].end]})
		if end == len(words) {
			break
		}
	}
	return out
}

func splitWords(text string) []word {
	var out []word
	start := -1
	for i, r := range text {
		switch {
		case unicode.IsSpace(r) && start >= 0:
			out = append(out, word{start, i})
			start = -1
		case !unicode.IsSpace(r) && start < 0:
			start = i
		}
	}
	if start >= 0 {
		out = append(out, word{start, len(text)})
	}
	return out
}

func EstimateTokens(text string) int {
	return (len(splitWords(text))*tokensPerWordGroup + wordsPerFourTokens - 1) / wordsPerFourTokens
}

func HashContent(model, text string) string {
	sum := sha256.Sum256([]byte(model + "\n" + strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:])[:hashLength]
}
