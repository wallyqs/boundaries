package learn

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strconv"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
)

// GEPA can score host errors as failed examples. Save the first provider
// error separately so an interrupted or failed run cannot produce a report.
type gepaLM struct {
	dspi.LM
	ctx context.Context
	err error
}

func (lm *gepaLM) Forward(request dspi.LMRequest) (dspi.LMResponse, error) {
	if lm.err == nil {
		lm.err = lm.ctx.Err()
	}
	if lm.err != nil {
		return dspi.LMResponse{}, lm.err
	}
	response, err := lm.LM.Forward(request)
	lm.err = err
	return response, err
}

type gepaRandom struct {
	random *rand.Rand
}

func newGEPARandom(seed uint64) *gepaRandom {
	return &gepaRandom{random: rand.New(rand.NewPCG(seed, 1))}
}

func (r *gepaRandom) generator(seed dspi.Value) (*rand.Rand, error) {
	if seed == nil {
		return r.random, nil
	}
	n, err := strconv.ParseInt(dspi.ValueString(seed), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid GEPA random seed: %w", err)
	}
	return newGEPARandom(uint64(n)).random, nil
}

func (r *gepaRandom) Reseed(seed dspi.Value) error {
	random, err := r.generator(seed)
	if err == nil {
		r.random = random
	}
	return err
}

func (r *gepaRandom) SampleIndices(seed dspi.Value, population, size int64) ([]int64, error) {
	if size < 0 || size > population {
		return nil, fmt.Errorf("cannot sample %d from %d examples", size, population)
	}
	indices, err := r.ShuffleIndices(seed, population)
	if err != nil {
		return nil, err
	}
	return indices[:size], nil
}

func (r *gepaRandom) ShuffleIndices(seed dspi.Value, population int64) ([]int64, error) {
	if population < 0 {
		return nil, fmt.Errorf("negative GEPA population")
	}
	random, err := r.generator(seed)
	if err != nil {
		return nil, err
	}
	order := random.Perm(int(population))
	indices := make([]int64, len(order))
	for i, v := range order {
		indices[i] = int64(v)
	}
	return indices, nil
}

func (r *gepaRandom) TraceChoice(candidates dspi.Value) (int64, error) {
	list, ok := candidates.(*dspi.List)
	if !ok || len(list.Items) == 0 {
		return 0, fmt.Errorf("GEPA trace choice needs a nonempty list")
	}
	return int64(r.random.IntN(len(list.Items))), nil
}

func (r *gepaRandom) Randint(seed dspi.Value, min, max int64) (int64, error) {
	random, err := r.generator(seed)
	if err != nil {
		return 0, err
	}
	if max < min {
		return 0, fmt.Errorf("invalid GEPA random range %d..%d", min, max)
	}
	n := uint64(max) - uint64(min) + 1
	if n == 0 {
		return int64(random.Uint64()), nil
	}
	return int64(uint64(min) + random.Uint64N(n)), nil
}

func (r *gepaRandom) Random(seed dspi.Value) (float64, error) {
	random, err := r.generator(seed)
	if err != nil {
		return 0, err
	}
	return random.Float64(), nil
}

func (r *gepaRandom) Poisson(dspi.Value, float64) (int64, error) {
	return 0, fmt.Errorf("GEPA does not use Poisson sampling")
}
