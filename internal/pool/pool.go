package pool

import (
	"sync"
)

type Reseter interface {
	Reset()
}

type Pool[R Reseter] struct {
	pool sync.Pool
}

func (p *Pool[R]) Get() R {
	val := p.pool.Get()
	if val == nil {
		var zero R
		return zero
	}
	return val.(R)
}

func (p *Pool[R]) Put(value R) {
	value.Reset()
	p.pool.Put(value)
}

func New[R Reseter](newFn ...func() R) *Pool[R] {
	var factory func() any

	if len(newFn) > 0 && newFn[0] != nil {
		fn := newFn[0]
		factory = func() any {
			return fn()
		}
	}

	return &Pool[R]{
		pool: sync.Pool{New: factory},
	}
}
