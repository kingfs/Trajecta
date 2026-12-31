package transfer

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/kingfs/Trajecta/internal/store"
)

// Channel identity on the wire of a transfer is (normalised base_url,
// plaintext api key). Two source deployments that were ever configured with
// the same endpoint and the same credential are the same channel, no matter
// what operators named them; the same endpoint with a different credential is
// a different channel.

func normalizeBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" {
		return strings.ToLower(strings.TrimRight(s, "/"))
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	// Fragments do not route anywhere; drop them. Query strings are kept
	// verbatim (they are rare and meaningful to some gateways).
	u.Fragment = ""
	return u.String()
}

func channelMatchKey(baseURL, apiKey string) string {
	return normalizeBaseURL(baseURL) + "\x00" + apiKey
}

// targetChannel is a minimal projection of one target deployment's channel.
type targetChannel struct {
	id             string
	name           string
	baseURL        string
	providerPreset string
	enabled        bool
	apiKey         string // decrypted; "" when absent or undecryptable
	keyDecryptErr  error
	hasExtras      bool // channel_credentials has at least one row for this channel
}

func loadTargetChannels(ctx context.Context, view *store.Store) ([]targetChannel, error) {
	rows, err := view.TransferQuery(ctx, `SELECT c.id, c.name, c.base_url, c.provider_preset, c.enabled, c.api_key_ciphertext,
		EXISTS (SELECT 1 FROM channel_credentials cc WHERE cc.channel_id = c.id)
		FROM channel_configs c`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []targetChannel
	for rows.Next() {
		var tc targetChannel
		var keyBlob []byte
		var enabled, hasExtras any
		if err := rows.Scan(&tc.id, &tc.name, &tc.baseURL, &tc.providerPreset, &enabled, &keyBlob, &hasExtras); err != nil {
			return nil, err
		}
		tc.enabled = anyBool(enabled)
		tc.hasExtras = anyBool(hasExtras)
		if len(keyBlob) > 0 {
			key, err := view.TransferDecryptSecretString(string(keyBlob))
			if err != nil {
				tc.keyDecryptErr = err
			} else {
				tc.apiKey = key
			}
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}

// channelResolver decides, for every source channel, whether it merges into
// a target channel or is created as a new one. It owns the source→target id
// map every other table consults for channel references.
type channelResolver struct {
	idMap   map[string]string
	log     *Logger
	cmap    map[string]string
	created []string
	reused  []ChannelReuse
	// channelsTouched marks channels whose rows (existing or new) received at
	// least one reference during this import; used for the initialized marker.
	channelsTouched map[string]bool
	// strategyCreate forces every un-mapped source channel to become a new
	// channel instead of merging into an id/endpoint match.
	strategyCreate bool
	// createdTargets marks target channel ids created by this import, and
	// createdPrimary carries their plaintext primary key so channel_credentials
	// can dedupe an extra key against the channel's own primary key.
	createdTargets map[string]bool
	createdPrimary map[string]string
	// credentialIDMap maps source credential ids onto the target credential id
	// they merged into, keyed by source channel id. It is consulted when a log
	// row or upstream exchange references a pooled credential.
	credentialIDMap map[string]map[string]string
	// targetMultiKey records which target channels have at least one extra
	// credential row (existing in the target or imported by this bundle). The
	// target ID shape depends on it: a single-key channel's runtime target ID is
	// the channel ID, while a key pool uses <channel>:<credential>.
	targetMultiKey map[string]bool
}

type ChannelReuse struct {
	SourceID   string `json:"source_id"`
	TargetID   string `json:"target_id"`
	Matched    string `json:"matched"` // "map" | "id" | "base_url+key" | "create"
	BaseURL    string `json:"base_url"`
	SourceName string `json:"source_name"`
	TargetName string `json:"target_name"`
	TargetKept bool   `json:"target_kept"` // target row kept verbatim (always true for merges)
}

func newChannelResolver(log *Logger, channelMap map[string]string) *channelResolver {
	return &channelResolver{
		idMap:           map[string]string{},
		cmap:            channelMap,
		log:             log,
		channelsTouched: map[string]bool{},
		createdTargets:  map[string]bool{},
		createdPrimary:  map[string]string{},
		credentialIDMap: map[string]map[string]string{},
		targetMultiKey:  map[string]bool{},
	}
}

func (r *channelResolver) markCreated(targetID, primaryKey string) {
	r.created = append(r.created, targetID)
	r.channelsTouched[targetID] = true
	r.createdTargets[targetID] = true
	r.createdPrimary[targetID] = primaryKey
}

// resolve maps one source channel onto a target channel id. It returns the
// target id and whether the target row already existed (merge) or was created
// by this import.
func (r *channelResolver) resolve(src channelConfigRow, target []targetChannel, targetByID map[string]*targetChannel, targetByKey map[string]*targetChannel) (dstID string, existed bool, err error) {
	// 1. Explicit operator mapping wins.
	if dst, ok := r.cmap[src.ID]; ok {
		t, ok := targetByID[dst]
		if !ok {
			return "", false, fmt.Errorf("--channel-map %q -> %q: target channel %q does not exist", src.ID, dst, dst)
		}
		r.idMap[src.ID] = dst
		r.reused = append(r.reused, ChannelReuse{SourceID: src.ID, TargetID: dst, Matched: "map", BaseURL: src.BaseURL, SourceName: src.Name, TargetName: t.name, TargetKept: true})
		r.channelsTouched[dst] = true
		r.log.Infof("channel %q (%s) mapped onto existing channel %q (%s) by --channel-map", src.Name, src.ID, t.name, dst)
		return dst, true, nil
	}
	if r.strategyCreate {
		// --channel-strategy create: never merge, always create unless the
		// operator mapped the channel explicitly (handled above).
		newID := src.ID
		if _, collision := targetByID[newID]; collision {
			newID = uuid.NewString()
		}
		r.idMap[src.ID] = newID
		r.markCreated(newID, src.APIKey)
		r.log.Infof("channel %q (%s) creates new channel %s (--channel-strategy create)", src.Name, src.ID, newID)
		return newID, false, nil
	}
	// 2. Exact id reuse: the source channel id already exists in the target
	//    and has the same endpoint; this is the common "same deployment
	//    recorded twice" case (e.g. re-importing after an archive).
	if t, ok := targetByID[src.ID]; ok {
		if normalizeBaseURL(t.baseURL) == normalizeBaseURL(src.BaseURL) && t.apiKey == src.APIKey {
			r.idMap[src.ID] = src.ID
			r.reused = append(r.reused, ChannelReuse{SourceID: src.ID, TargetID: src.ID, Matched: "id", BaseURL: src.BaseURL, SourceName: src.Name, TargetName: t.name, TargetKept: true})
			r.channelsTouched[src.ID] = true
			r.log.Infof("channel %q (%s) matches target channel with the same id; keeping target row", src.Name, src.ID)
			return src.ID, true, nil
		}
		// Id exists but provenance differs: reassign to avoid mixing two
		// different upstreams under one id.
		newID := uuid.NewString()
		r.idMap[src.ID] = newID
		r.markCreated(newID, src.APIKey)
		r.log.Warnf("channel %q (%s) id collides with a different target channel (%s); importing as new id %s", src.Name, src.ID, t.name, newID)
		return newID, false, nil
	}
	// 3. Natural identity: normalised base_url + plaintext api key.
	if t, ok := targetByKey[channelMatchKey(src.BaseURL, src.APIKey)]; ok {
		r.idMap[src.ID] = t.id
		r.reused = append(r.reused, ChannelReuse{SourceID: src.ID, TargetID: t.id, Matched: "base_url+key", BaseURL: src.BaseURL, SourceName: src.Name, TargetName: t.name, TargetKept: true})
		r.channelsTouched[t.id] = true
		r.log.Infof("channel %q (%s) matches existing channel %q (%s) by base_url+api key; skipping channel row, unioning models", src.Name, src.ID, t.name, t.id)
		return t.id, true, nil
	}
	// 4. New channel.
	newID := src.ID
	if _, collision := targetByID[newID]; collision {
		newID = uuid.NewString()
	}
	r.idMap[src.ID] = newID
	r.markCreated(newID, src.APIKey)
	r.log.Infof("channel %q (%s) creates new channel %s", src.Name, src.ID, newID)
	return newID, false, nil
}

func (r *channelResolver) remapID(sourceID string) string {
	if mapped, ok := r.idMap[sourceID]; ok {
		return mapped
	}
	return sourceID
}

func (r *channelResolver) remapRouteTarget(v string) string {
	if v == "" {
		return v
	}
	// A source channel id may itself contain colons (e.g. "team:prod"), so an
	// exact channel-id match is checked first (the old single-key routing
	// stored the channel id in selected_upstream_id). Otherwise the channel
	// segment is the longest known source channel id that prefixes v followed
	// by ":". Splitting on the first colon would misread "team:prod:cred" as
	// channel "team" + credential "prod:cred" and leave the reference on a
	// dead source id.
	sourceID, credential, ok := r.resolveReference(v)
	if !ok {
		return v
	}
	return r.targetRouteID(sourceID, credential)
}

// remapTargetID maps an upstream/target reference onto the target channel's
// runtime target ID. It differs from remapRouteTarget: a single-key channel's
// runtime target ID is the bare channel ID, while a key-pool channel uses
// <channel>:<credential>. The source value may be an old bare channel ID or any
// <channel>:<credential> route target.
func (r *channelResolver) remapTargetID(v string) string {
	if v == "" {
		return v
	}
	sourceID, credential, ok := r.resolveReference(v)
	if !ok {
		return v
	}
	targetChannelID := r.idMap[sourceID]
	if !r.targetMultiKey[targetChannelID] {
		return targetChannelID
	}
	return targetChannelID + ":" + r.mappedCredential(sourceID, credential)
}

func (r *channelResolver) targetRouteID(sourceID, credential string) string {
	return r.idMap[sourceID] + ":" + r.mappedCredential(sourceID, credential)
}

func (r *channelResolver) mappedCredential(sourceID, credential string) string {
	mapped := r.remapCredential(sourceID, credential)
	if strings.TrimSpace(mapped) == "" {
		return "default"
	}
	return mapped
}

// resolveReference splits a source target reference into its source channel
// and credential. An exact channel ID (legacy single-key logs) has credential
// "default"; a <channel>:<credential> value is matched by the longest source
// channel id prefix so channel ids containing colons stay intact.
func (r *channelResolver) resolveReference(v string) (sourceID, credential string, ok bool) {
	if _, exists := r.idMap[v]; exists {
		return v, "default", true
	}
	return r.longestSourceChannelPrefix(v)
}

// markTargetMultiKey records that a target channel has extra credentials, so
// target references imported afterwards use its key-pool target ID shape.
func (r *channelResolver) markTargetMultiKey(targetChannelID string) {
	if targetChannelID == "" {
		return
	}
	if r.targetMultiKey == nil {
		r.targetMultiKey = map[string]bool{}
	}
	r.targetMultiKey[targetChannelID] = true
}

// longestSourceChannelPrefix finds the longest source channel id id in idMap
// for which v is "id:<credential>". It returns the source id and the
// credential suffix (which may itself contain colons).
func (r *channelResolver) longestSourceChannelPrefix(v string) (string, string, bool) {
	best := ""
	for sourceID := range r.idMap {
		if len(sourceID) <= len(best) {
			continue
		}
		if strings.HasPrefix(v, sourceID+":") {
			best = sourceID
		}
	}
	if best == "" {
		return "", "", false
	}
	return best, strings.TrimPrefix(v, best+":"), true
}

// remapCredential translates a source credential id to the target credential
// id it merged into. Credential ids that the bundle did not carry (the primary
// "default" key, or a credential that was already deleted on the source) keep
// their value.
func (r *channelResolver) remapCredential(sourceChannelID, credentialID string) string {
	if credentialID == "" {
		return credentialID
	}
	byChannel, ok := r.credentialIDMap[sourceChannelID]
	if !ok {
		return credentialID
	}
	if mapped, ok := byChannel[credentialID]; ok {
		return mapped
	}
	return credentialID
}

// mapCredential records the target credential id a source credential merged
// into. The first decision for a source credential wins, so a malformed bundle
// that repeats one id cannot make the mapping depend on a later row.
func (r *channelResolver) mapCredential(sourceChannelID, sourceCredentialID, targetCredentialID string) {
	// "default" is the synthesized primary credential id. A malformed extra
	// credential row may also carry id "default"; mapping that id would rewrite
	// every primary-key log and exchange reference of the channel to the extra
	// key. Primary history must win, so the reserved id is never remapped.
	if sourceChannelID == "" || sourceCredentialID == "" || sourceCredentialID == "default" || targetCredentialID == "" {
		return
	}
	if r.credentialIDMap == nil {
		r.credentialIDMap = map[string]map[string]string{}
	}
	byChannel := r.credentialIDMap[sourceChannelID]
	if byChannel == nil {
		byChannel = map[string]string{}
		r.credentialIDMap[sourceChannelID] = byChannel
	}
	if _, exists := byChannel[sourceCredentialID]; !exists {
		byChannel[sourceCredentialID] = targetCredentialID
	}
}

func (r *channelResolver) targetChannelID(sourceID string) (string, bool) {
	target, ok := r.idMap[sourceID]
	return target, ok
}

func (r *channelResolver) targetChannelCreated(targetID string) bool {
	return r.createdTargets[targetID]
}

func buildTargetMaps(target []targetChannel) (byID map[string]*targetChannel, byKey map[string]*targetChannel) {
	byID = make(map[string]*targetChannel, len(target))
	byKey = make(map[string]*targetChannel, len(target))
	for i := range target {
		t := &target[i]
		byID[t.id] = t
		if t.keyDecryptErr != nil {
			// Undecryptable key cannot match; skip it for key matching only.
			continue
		}
		key := channelMatchKey(t.baseURL, t.apiKey)
		if _, exists := byKey[key]; !exists {
			byKey[key] = t
		}
	}
	return byID, byKey
}
