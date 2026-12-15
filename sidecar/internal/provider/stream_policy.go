package provider

// StreamPolicy is how /api/stream plays one source. It is internal (never part of /api/platforms):
// a provider declares it through StreamPolicer, api/media.go reads it through StreamPolicyOf.
type StreamPolicy struct {
	// CacheFirst: the whole file must land in the stream cache before it plays (the stream cannot be
	// proxied with ranges), so the URL is never proxied.
	CacheFirst bool
	// DefaultExt is the extension the cached file gets when neither the song nor the resolved URL names one.
	// StreamPolicyOf never returns it empty.
	DefaultExt string
}

// defaultStreamExt is the cache extension for a source that declares none.
const defaultStreamExt = "mp3"

// StreamPolicyOf returns how /api/stream plays p. A provider that declares nothing proxies its URL and caches as mp3.
func StreamPolicyOf(p Provider) StreamPolicy {
	var sp StreamPolicy
	switch x := p.(type) {
	case *Fake:
		sp = x.Stream
	case StreamPolicer:
		sp = x.StreamPolicy()
	}
	if sp.DefaultExt == "" {
		sp.DefaultExt = defaultStreamExt
	}
	return sp
}
