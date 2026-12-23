package api

import "sync"

// listReaders is how many reads one list call runs side by side; each read is a stored-item or object read.
const listReaders = 12

// inOrder runs read for each index, at most listReaders at a time, and keeps the results in index order, so a list
// built from many small reads waits for the slowest read and not for their sum.
func inOrder[T any](n int, read func(i int) T) []T {
	out := make([]T, n)
	slots := make(chan struct{}, listReaders)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			out[i] = read(i)
		}()
	}
	wg.Wait()
	return out
}
