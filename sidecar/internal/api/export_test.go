package api

// SetUpdateSourceForTest points the update check at a fake release and picks packages as if the
// sidecar ran on goos/goarch.
func (s *Server) SetUpdateSourceForTest(url, goos, goarch string) {
	s.updMu.Lock()
	defer s.updMu.Unlock()
	s.updateURL, s.updGOOS, s.updGOARCH = url, goos, goarch
}
