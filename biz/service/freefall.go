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

// UpdateFreefallConfig validates and persists the Freefall CLI bridge settings.
// The disk write runs outside cfgMu (R8/I3) on a deep snapshot.
func (s *Service) UpdateFreefallConfig(next config.FreefallConfig) error {
	s.cfgMu.Lock()
	previous := s.cfg.Freefall
	s.cfg.Freefall = next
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
