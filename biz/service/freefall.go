package service

import "github.com/yi-nology/open-voice-bridge/internal/config"

// FreefallConfig returns the live Freefall CLI bridge configuration.
func (s *Service) FreefallConfig() config.FreefallConfig {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	out := s.cfg.Freefall
	if s.cfg.Freefall.Overlay != nil {
		v := *s.cfg.Freefall.Overlay
		out.Overlay = &v
	}
	return out
}

// UpdateFreefallConfig normalizes, validates, and persists the Freefall CLI
// bridge settings. The disk write runs outside cfgMu (R8/I3) on a deep copy,
// so the running config, the manager, and disk stay identical.
func (s *Service) UpdateFreefallConfig(next config.FreefallConfig) error {
	cfg := config.Default()
	cfg.Freefall = next
	cfg.NormalizeFreefall()
	normalized := cfg.Freefall

	s.cfgMu.Lock()
	previous := s.cfg.Freefall
	if previous.Overlay != nil {
		v := *previous.Overlay
		previous.Overlay = &v
	}
	s.cfg.Freefall = normalized
	snapshot := s.configSnapshotLocked()
	s.cfgMu.Unlock()

	if err := s.persistConfig(snapshot); err != nil {
		s.cfgMu.Lock()
		s.cfg.Freefall = previous
		s.cfgMu.Unlock()
		return err
	}
	return nil
}
