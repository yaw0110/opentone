package provider

import (
	"fmt"
	"sync"
	"testing"
)

func TestRegistryConcurrentReplace(t *testing.T) {
	r := NewRegistry(&Fake{IDVal: "init", NameVal: "init"})
	const n = 200
	var wg sync.WaitGroup
	wg.Add(n * 4)
	for i := 0; i < n; i++ {
		i := i
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("p%d", i%10)
			r.Replace(&Fake{IDVal: id, NameVal: id})
		}()
		go func() {
			defer wg.Done()
			r.Get(fmt.Sprintf("p%d", i%10))
		}()
		go func() {
			defer wg.Done()
			_ = r.All()
		}()
		go func() {
			defer wg.Done()
			_ = r.Infos()
		}()
	}
	wg.Wait()
}
