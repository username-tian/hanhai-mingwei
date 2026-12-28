//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package gateway

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"

	"hanhai-mingwei/internal/modelconfig"
)

// A provider's answer to a request it failed can say more than the caller
// asked for: it may echo the request whole, the credential that proved it
// included. A provider's driver keeps such an answer to itself and reports the
// failure in an error of its own; a relay hands the provider's answer on as it
// is. So what would tell the instance's credential is taken out of a failing
// answer here, before a byte of it reaches the caller, and out of anything the
// record of the call keeps.

// redactedRelayValue stands in a provider's answer where a credential was.
const redactedRelayValue = "[redacted]"

// relayErrorAnswerBytes is the most of a failing answer that is read, to be
// redacted before it is handed on. A longer one is cut there.
const relayErrorAnswerBytes = 1 << 20

// relaySecrets is what would tell the instance's credential in a provider's
// answer: each key and token its credential card names, and the whole of a
// credential that is not a card.
func relaySecrets(target *modelconfig.Target) []string {
	card := ""
	if target != nil {
		if config := target.APIConfig; config != nil && config.ApiKey != nil {
			card = *config.ApiKey
		}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(card), &fields); err != nil || fields == nil {
		if secret := strings.TrimSpace(card); secret != "" {
			return []string{secret}
		}
		return nil
	}
	// A card as a provider's page saves it keeps its fields under "api_key".
	if nested, ok := fields["api_key"]; ok {
		var inner map[string]json.RawMessage
		if err := json.Unmarshal(nested, &inner); err == nil && inner != nil {
			fields = inner
		}
	}
	var secrets []string
	for name, raw := range fields {
		if !credentialField(name) {
			continue
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			continue
		}
		if value = strings.TrimSpace(value); value != "" {
			secrets = append(secrets, value)
		}
	}
	return secrets
}

// credentialField reports whether a field of a provider's answer carries a
// credential: its name says an API key, a token, an authorization or a secret.
// A name that merely counts tokens, or names a kind of them, is not one.
func credentialField(key string) bool {
	normalized := strings.NewReplacer("-", "", "_", "", ".", "", " ", "").Replace(strings.ToLower(key))
	for _, name := range []string{
		"apikey", "apitoken", "accesstoken", "refreshtoken", "authtoken", "idtoken",
		"authorization", "clientsecret", "privatekey", "password", "passwd", "secret", "credential",
	} {
		if normalized == name || strings.HasSuffix(normalized, name) {
			return true
		}
	}
	return normalized == "token" || normalized == "key"
}

// redactRelay is a failing answer of a provider with the instance's credential
// taken out: the value of each field a credential is carried in, wherever the
// answer reads as JSON, and each secret itself wherever the answer carries it,
// in the spellings a JSON string and a form give it. An answer with nothing to
// take out is returned as it was, byte for byte.
func redactRelay(answer []byte, secrets []string) []byte {
	if len(answer) == 0 {
		return answer
	}
	var value any
	if err := json.Unmarshal(answer, &value); err == nil && value != nil {
		if redactValue(value) || containsSecret(answer, secrets) {
			if encoded, err := json.Marshal(value); err == nil {
				answer = encoded
			}
		}
	}
	return eraseSecrets(answer, secrets)
}

// redactValue replaces the value of every credential field of a JSON value read
// back, at any depth, and reports whether it replaced any. A credential field
// that holds other fields is looked into rather than replaced whole, so that
// what is said around the credential in it is kept.
func redactValue(value any) bool {
	switch value := value.(type) {
	case map[string]any:
		redacted := false
		for key, child := range value {
			switch child.(type) {
			case map[string]any, []any:
				if redactValue(child) {
					redacted = true
				}
			default:
				if credentialField(key) && child != nil {
					value[key] = redactedRelayValue
					redacted = true
				}
			}
		}
		return redacted
	case []any:
		redacted := false
		for _, child := range value {
			if redactValue(child) {
				redacted = true
			}
		}
		return redacted
	}
	return false
}

// redactRelayText is text about a failed relay, for the record of the call,
// with the instance's secrets out of it.
func redactRelayText(text string, secrets []string) string {
	return string(eraseSecrets([]byte(text), secrets))
}

// secretSpellings is a secret as an answer may carry it: as it is, as a JSON
// string escapes it, and as a form encodes it.
func secretSpellings(secret string) []string {
	encoded, _ := json.Marshal(secret)
	return []string{secret, string(encoded[1 : len(encoded)-1]), url.QueryEscape(secret)}
}

// A secret too short to be told from the words around it is not erased from
// the text of an answer: erasing it would take the answer away with it. The
// fields of a JSON answer are redacted by name all the same.
const leastErasableSecret = 4

// containsSecret reports whether text carries any of the secrets.
func containsSecret(text []byte, secrets []string) bool {
	for _, secret := range secrets {
		if len(secret) < leastErasableSecret {
			continue
		}
		for _, spelled := range secretSpellings(secret) {
			if bytes.Contains(text, []byte(spelled)) {
				return true
			}
		}
	}
	return false
}

// eraseSecrets replaces each secret in text, in each spelling it may take,
// with the redacted value.
func eraseSecrets(text []byte, secrets []string) []byte {
	for _, secret := range secrets {
		if len(secret) < leastErasableSecret {
			continue
		}
		for _, spelled := range secretSpellings(secret) {
			text = bytes.ReplaceAll(text, []byte(spelled), []byte(redactedRelayValue))
		}
	}
	return text
}
