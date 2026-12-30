package transfer

import (
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/kingfs/Trajecta/internal/redaction"
	"github.com/kingfs/Trajecta/internal/store"
)

// targetCredentialSeed is one extra key that already existed on the target
// before this import began. Its plaintext key is used for dedupe; a row whose
// ciphertext cannot be decrypted still reserves its id so an import never
// overwrites it.
type targetCredentialSeed struct {
	id       string
	key      string
	keyKnown bool
	position int
}

// channelCredentialPool is the merge state of one target channel's extra keys.
type channelCredentialPool struct {
	byID         map[string]struct{}
	byKey        map[string]string
	maxPosition  int
	nextPosition int
}

// handleChannelCredentials merges a channel's additional API keys after
// channel_configs has resolved every source channel. The target channel's
// existing credentials win: a key already present (primary key included) is
// not created again and no target row is overwritten. A source key that is new
// keeps its source id only when that id is a valid channel credential id and
// is not taken by a different key in the target channel; otherwise it receives
// a fresh UUID and the source→target id mapping is recorded for log and
// exchange references. New rows always take the next sequential position.
func (s *importState) handleChannelCredentials(body io.Reader, size int64) error {
	rep := s.report("channel_credentials")
	if err := s.loadTargetCredentialSeeds(); err != nil {
		return err
	}
	return s.processJSONL("channel_credentials", size, body, func(line []byte) error {
		rep.Processed++
		src, err := decodeRow[channelCredentialRow](line)
		if err != nil {
			return err
		}
		targetChannelID, mapped := s.resolver.targetChannelID(src.ChannelID)
		if !mapped {
			rep.SkippedConflict++
			s.result.warn("channel credential %s references channel %s which has no resolved target channel; skipped", src.ID, src.ChannelID)
			return nil
		}
		if src.ID == "" || src.APIKeyCiphertext == "" {
			rep.SkippedConflict++
			if src.ID == "" {
				s.result.warn("channel credential for channel %s has no id; skipped", src.ChannelID)
			} else {
				s.result.warn("channel credential %s for channel %s has no API key; skipped", src.ID, src.ChannelID)
			}
			return nil
		}
		key := src.APIKeyCiphertext
		pool := s.credentialPoolFor(targetChannelID)
		if matchedID, duplicate := pool.byKey[key]; duplicate {
			s.resolver.mapCredential(src.ChannelID, src.ID, matchedID)
			if matchedID == src.ID {
				rep.SkippedUnchanged++
			} else {
				rep.Deduped++
			}
			return nil
		}
		targetCredentialID := src.ID
		if err := store.ValidateChannelCredentialID(targetCredentialID); err != nil {
			// Reserved, path-like or otherwise unrepresentable source ids must
			// never become routing targets: allocate a fresh UUID instead.
			targetCredentialID = ""
		} else if _, taken := pool.byID[targetCredentialID]; taken {
			// The source id already belongs to a different key on this target
			// channel. Keep the target row and import the source key under a
			// fresh id; the mapping carries log/exchange references along.
			targetCredentialID = ""
		}
		if targetCredentialID == "" {
			for {
				candidate := uuid.NewString()
				if _, taken := pool.byID[candidate]; taken {
					continue
				}
				if err := store.ValidateChannelCredentialID(candidate); err != nil {
					continue
				}
				targetCredentialID = candidate
				break
			}
		}
		// Position is assigned by import order: a created channel gets 0,1,2...
		// and a merged channel appends after its existing maximum position.
		position := pool.nextPosition
		if s.apply {
			record := store.ChannelCredentialRecord{
				ID:               targetCredentialID,
				ChannelID:        targetChannelID,
				Name:             src.Name,
				APIKeyCiphertext: []byte(key),
				APIKeyHint:       redaction.APIKeyHint(key),
				Enabled:          src.Enabled,
				Position:         position,
				CreatedAt:        parseTransferTime(src.CreatedAt),
				UpdatedAt:        parseTransferTime(src.UpdatedAt),
			}
			if err := s.view.UpsertImportedChannelCredential(record); err != nil {
				return fmt.Errorf("insert channel credential %s for channel %s: %w", targetCredentialID, targetChannelID, err)
			}
		}
		pool.byID[targetCredentialID] = struct{}{}
		pool.byKey[key] = targetCredentialID
		s.resolver.markTargetMultiKey(targetChannelID)
		if position > pool.maxPosition {
			pool.maxPosition = position
		}
		if pool.maxPosition+1 > pool.nextPosition {
			pool.nextPosition = pool.maxPosition + 1
		}
		s.resolver.mapCredential(src.ChannelID, src.ID, targetCredentialID)
		rep.Inserted++
		return nil
	})
}

// loadTargetCredentialSeeds reads every extra key already present on the
// target once. Decrypt failures are non-fatal: the reserved id still prevents
// an overwrite and the row is simply unavailable for plaintext-key dedupe.
func (s *importState) loadTargetCredentialSeeds() error {
	if s.targetCredentialsLoaded {
		return nil
	}
	s.targetCredentialsLoaded = true
	s.targetCredentialSeeds = map[string][]targetCredentialSeed{}
	rows, err := s.view.TransferQuery(s.ctx,
		`SELECT id, channel_id, api_key_ciphertext, position FROM channel_credentials ORDER BY channel_id ASC, position ASC, created_at ASC, id ASC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, channelID string
			ciphertext    []byte
			position      any
		)
		if err := rows.Scan(&id, &channelID, &ciphertext, &position); err != nil {
			return err
		}
		seed := targetCredentialSeed{id: id, position: int(anyInt64(position))}
		if len(ciphertext) > 0 {
			plain, err := s.view.TransferDecryptSecretString(string(ciphertext))
			if err != nil {
				s.log.Warnf("target channel %s credential %s could not be decrypted; import will not reuse or overwrite it: %v", channelID, id, err)
			} else {
				seed.key = plain
				seed.keyKnown = true
			}
		}
		s.targetCredentialSeeds[channelID] = append(s.targetCredentialSeeds[channelID], seed)
	}
	return rows.Err()
}

func (s *importState) credentialPoolFor(targetChannelID string) *channelCredentialPool {
	if pool, ok := s.credentialPools[targetChannelID]; ok {
		return pool
	}
	pool := &channelCredentialPool{
		byID:        map[string]struct{}{},
		byKey:       map[string]string{},
		maxPosition: -1,
	}
	// The channel's primary key routes as "default" and "order" is reserved by
	// the credentials sub-route; neither id may be taken by an extra key.
	pool.byID["default"] = struct{}{}
	pool.byID["order"] = struct{}{}
	if key, known := s.targetChannelPrimaryKey(targetChannelID); known && key != "" {
		// The channel's primary key is routing credential "default".
		pool.byKey[key] = "default"
	}
	for _, seed := range s.targetCredentialSeeds[targetChannelID] {
		pool.byID[seed.id] = struct{}{}
		if seed.keyKnown && seed.key != "" {
			if _, exists := pool.byKey[seed.key]; !exists {
				pool.byKey[seed.key] = seed.id
			}
		}
		if seed.position > pool.maxPosition {
			pool.maxPosition = seed.position
		}
	}
	pool.nextPosition = pool.maxPosition + 1
	s.credentialPools[targetChannelID] = pool
	return pool
}

func (s *importState) targetChannelPrimaryKey(targetID string) (string, bool) {
	if s.resolver.targetChannelCreated(targetID) {
		return s.resolver.createdPrimary[targetID], true
	}
	if target, ok := s.baseTargets[targetID]; ok {
		if target.keyDecryptErr != nil {
			return "", false
		}
		return target.apiKey, true
	}
	return "", false
}

func parseTransferTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return t
}
