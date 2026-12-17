package lsp

import "slices"

// SpecFor 是服务语言 lang 的内置 Spec（主服务器，不算附加的）。
func SpecFor(lang string) (Spec, bool) {
	for _, s := range Specs() {
		if !s.Extra && slices.Contains(s.Langs, lang) {
			return s, true
		}
	}
	return Spec{}, false
}

// SpecForPath 是管文件 path（按扩展名）的内置 Spec（主服务器，不算附加的）。
func SpecForPath(path string) (Spec, bool) {
	for _, s := range Specs() {
		if !s.Extra && s.Handles(path) {
			return s, true
		}
	}
	return Spec{}, false
}

// Capabilities 是服务器就绪后报的能力；没就绪时 ok 为 false。
func (s *Server) Capabilities() (caps ServerCapabilities, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sess == nil || !s.sess.ready {
		return ServerCapabilities{}, false
	}
	return s.sess.caps, true
}
