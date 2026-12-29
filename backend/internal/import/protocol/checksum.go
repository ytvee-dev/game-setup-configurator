package protocol

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
)

// PacketChecksum returns the checksum used by acceptBatch.
func PacketChecksum(packet json.RawMessage) (string, error) {
	canonical, err := canonicalJSON(packet)
	if err != nil {
		return "", err
	}
	return checksum(canonical), nil
}

func checksum(raw []byte) string {
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func canonicalJSON(raw []byte) ([]byte, error) {
	if !jsontext.Value(raw).IsValid() {
		return nil, errors.New("invalid JSON")
	}

	// Sorting map keys keeps array order and repetitions intact. Keep numbers
	// in the transmitted decimal representation to avoid rounding observations.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return jsonv2.Marshal(value, jsonv2.Deterministic(true), jsonv2.WithMarshalers(
		jsonv2.MarshalFunc(func(number json.Number) ([]byte, error) {
			return []byte(number), nil
		}),
	))
}
