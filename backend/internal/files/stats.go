package files

import (
	"context"
	"encoding/json"
	"iter"
)

const MaxStats = 1024

type StatResult struct {
	Details Details
	Err     error
}

type BatchStatter interface {
	Stats(context.Context, []string) ([]StatResult, error)
}

// Escaping a path for a ticket request can take several bytes per character.
func StatBatches(paths []string) iter.Seq[[]string] {
	return func(yield func([]string) bool) {
		const budget = 32<<10 - len(`{"paths":[]}`)
		start, size := 0, 0
		for i, path := range paths {
			encoded, _ := json.Marshal(path)
			n := len(encoded) + 1
			if i > start && (i-start == MaxStats || size+n > budget) {
				if !yield(paths[start:i]) {
					return
				}
				start, size = i, 0
			}
			size += n
		}
		if start < len(paths) {
			yield(paths[start:])
		}
	}
}

func Stats(ctx context.Context, place FS, paths []string) ([]StatResult, error) {
	results := make([]StatResult, 0, len(paths))
	if batch, ok := place.(BatchStatter); ok && len(paths) > 1 {
		for names := range StatBatches(paths) {
			found, err := batch.Stats(ctx, names)
			if err != nil {
				return nil, err
			}
			if len(found) != len(names) {
				return nil, &Error{Code: Invalid}
			}
			results = append(results, found...)
		}
		return results, nil
	}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := place.Stat(ctx, p)
		results = append(results, StatResult{Details: info, Err: err})
	}
	return results, nil
}
