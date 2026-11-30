package directsha

// SelfTest hashes inputs of many lengths at each alignment, with different
// bytes just outside them, and pairs of nodes. It returns one hash over all
// the results, for a guest to compare with the native one. The lengths are
// on both sides of a word, of a block with and without its padding, and of
// the chunks that Double loads.
func SelfTest() Node {
	const chunk = 4096
	var lengths []int
	for n := 0; n <= 200; n++ {
		lengths = append(lengths, n)
	}
	for _, near := range []int{chunk - 64, chunk, 2 * chunk, 3*chunk + 64} {
		for n := near - 12; n <= near+12; n++ {
			lengths = append(lengths, n)
		}
	}

	// Words give the bytes a known alignment.
	words := make([]uint32, (lengths[len(lengths)-1]+16)/4+1)
	raw := bytesOf(words)
	var all [2]Node
	for at := 0; at < 4; at++ {
		for _, n := range lengths {
			// Change every byte for each length, so that stale ones
			// from the last input would show.
			seed := byte(n*31 + at)
			for i := range raw[:n+8] {
				raw[i] = seed + byte(i*7) + byte(i>>8)
			}
			Double(&all[1], raw[at:at+n])
			Pair(&all[0], &all)
		}
	}

	// The output can be either input.
	Pair(&all[1], &all)
	Pair(&all[0], &all)

	return all[0]
}
