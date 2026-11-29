package pool

import (
	"reflect"
	"sync"
)

type Reseter interface {
	Reset()
}

type Pool[R Reseter] struct {
	pool sync.Pool
}

func (p *Pool[R]) Get() R {
	return p.pool.Get().(R)
}

func (p *Pool[R]) Put(value R) {
	value.Reset()
	p.pool.Put(value)
}

func New[R Reseter]() *Pool[R] {
	var zero R
	t := reflect.TypeOf(zero).Elem()

	return &Pool[R]{
		pool: sync.Pool{
			New: func() any {
				return reflect.New(t).Interface()
			},
		},
	}
}
