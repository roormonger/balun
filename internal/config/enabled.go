package config

import (
	"fmt"
	"strings"
)

// A profile is on or off. A profile can only be on when it is complete (it can be checked offline)
// and when no other profile that is on watches the same category, so no download is claimed twice.
// Whether its categories and folders really exist is checked by the GUI when it is turned on.

// Enabled says whether the profile is on. Profiles saved before the switch existed are on.
func (p Profile) Enabled() bool { return !p.Disabled }

// Incomplete lists what is missing from a profile before it can be turned on, in plain words.
func (p Profile) Incomplete() []string {
	var out []string
	q := cloneProfile(p)
	if err := q.Validate(); err != nil {
		out = append(out, capital(err.Error()))
	}
	if _, ok := EncoderByID(q.Video.Encoder); !ok {
		out = append(out, "Choose a video encoder.")
	}
	return out
}

func capital(s string) string {
	if s == "" {
		return s
	}
	s = strings.TrimRight(s, ".")
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// conflicts lists the automatic profiles that are on and watch a category this one watches. Only an
// automatic profile watches anything, and the profile itself is not compared with itself.
func conflicts(p Profile, all []Profile) []string {
	var out []string
	if p.Mode != ModeAuto {
		return out
	}
	for _, o := range all {
		if o.ID == p.ID || o.Disabled || o.Mode != ModeAuto {
			continue
		}
		if p.Category != "" && o.Category == p.Category {
			out = append(out, fmt.Sprintf("“%s” already watches the torrent category “%s”.", o.Name, p.Category))
		}
		if p.SabCategory != "" && o.SabCategory == p.SabCategory {
			out = append(out, fmt.Sprintf("“%s” already watches the usenet category “%s”.", o.Name, p.SabCategory))
		}
	}
	return out
}

// ProfileProblems says what keeps a saved profile from being on: what is missing from it, and the
// profiles that are on and watch the same categories.
func (s *Service) ProfileProblems(p Profile) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append(p.Incomplete(), conflicts(p, s.profiles)...)
}

// ActiveProfiles are the profiles that watch categories: automatic ones that are on, in order (the
// first one to watch a category wins).
func (s *Service) ActiveProfiles() []Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Profile
	for _, p := range s.profiles {
		if !p.Disabled && p.Mode == ModeAuto {
			out = append(out, cloneProfile(p))
		}
	}
	return out
}

// SetProfileEnabled turns a profile on or off. Turning one on is refused, with the reasons, while
// it is incomplete or another profile that is on watches the same category.
func (s *Service) SetProfileEnabled(id string, on bool) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.profiles {
		if p.ID != id {
			continue
		}
		if on && p.Disabled {
			if probs := append(p.Incomplete(), conflicts(p, s.profiles)...); len(probs) > 0 {
				return Profile{}, &NotReadyError{Name: p.Name, Problems: probs}
			}
		}
		next := append([]Profile(nil), s.profiles...)
		next[i].Disabled = !on
		if err := s.st.SetJSON(profilesSection, next); err != nil {
			return Profile{}, err
		}
		s.profiles = next
		return cloneProfile(next[i]), nil
	}
	return Profile{}, ErrNotFound
}

// NotReadyError is a profile that cannot be turned on yet.
type NotReadyError struct {
	Name     string
	Problems []string
}

func (e *NotReadyError) Error() string {
	return "“" + e.Name + "” cannot be turned on yet: " + strings.Join(e.Problems, " ")
}
