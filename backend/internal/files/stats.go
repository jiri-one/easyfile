package files

import (
	"context"
	"slices"
)

const MaxStats = 1024

type StatResult struct {
	Details Details
	Err     error
}

type BatchStatter interface {
	Stats(context.Context, []string) ([]StatResult, error)
}

func Stats(ctx context.Context, place FS, paths []string) ([]StatResult, error) {
	results := make([]StatResult, 0, len(paths))
	if batch, ok := place.(BatchStatter); ok && len(paths) > 1 {
		for names := range slices.Chunk(paths, MaxStats) {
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
