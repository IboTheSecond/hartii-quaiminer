//go:build !amd64 || gccgo || appengine

package blake2b

// Targets without the amd64 assembly dispatcher use the same portable
// implementation that the dispatcher selects on CPUs without SIMD support.
func f(h *[8]uint64, m *[16]uint64, c0, c1, flag, rounds uint64) {
	fGeneric(h, m, c0, c1, flag, rounds)
}
