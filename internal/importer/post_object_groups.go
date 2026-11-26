package importer

import (
	"cmp"
	"iter"
	"slices"
)

// postObjectGroups yields each strongly connected component after its
// dependencies. A cycle becomes one storage transaction. The iterative Tarjan
// traversal keeps long chains within the same memory bound as the WXR index.
func postObjectGroups(order []int64, dependencies map[int64][]int64) iter.Seq[[]int64] {
	return func(yield func([]int64) bool) {
		type vertex struct {
			position, number, low int
			onStack               bool
		}
		type frame struct {
			id   int64
			next int
		}
		vertices := make(map[int64]*vertex, len(order))
		for pos, id := range order {
			vertices[id] = &vertex{position: pos}
		}
		var active []int64
		var path []frame
		number := 0
		enter := func(id int64) {
			number++
			v := vertices[id]
			v.number, v.low, v.onStack = number, number, true
			active = append(active, id)
			path = append(path, frame{id: id})
		}
		for _, start := range order {
			if vertices[start].number != 0 {
				continue
			}
			enter(start)
			for len(path) > 0 {
				cur := &path[len(path)-1]
				v := vertices[cur.id]
				edges := dependencies[cur.id]
				if cur.next < len(edges) {
					id := edges[cur.next]
					cur.next++
					next := vertices[id]
					switch {
					case next == nil:
						// The resolver will report an absent WXR identity.
					case next.number == 0:
						enter(id)
					case next.onStack:
						v.low = min(v.low, next.number)
					}
					continue
				}
				id := cur.id
				path = path[:len(path)-1]
				if len(path) > 0 {
					parent := vertices[path[len(path)-1].id]
					parent.low = min(parent.low, v.low)
				}
				if v.low != v.number {
					continue
				}
				group := make([]int64, 0, 1)
				for {
					member := active[len(active)-1]
					active = active[:len(active)-1]
					vertices[member].onStack = false
					group = append(group, member)
					if member == id {
						break
					}
				}
				slices.SortFunc(group, func(a, b int64) int {
					return cmp.Compare(vertices[a].position, vertices[b].position)
				})
				if !yield(group) {
					return
				}
			}
		}
	}
}
