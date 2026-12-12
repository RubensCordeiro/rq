package fakeserver

func SetMaxEntries(n int) func() {
	old := maxEntries
	maxEntries = n
	return func() { maxEntries = old }
}

func SetMaxBodyBytes(n int) func() {
	old := maxBodyBytes
	maxBodyBytes = n
	return func() { maxBodyBytes = old }
}
