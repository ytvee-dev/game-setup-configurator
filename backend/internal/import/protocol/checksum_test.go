package protocol_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/import/protocol"
)

func TestPacketChecksumUsesCompactUTF8AndPreservesArrayEntries(t *testing.T) {
	input := []byte(`{ "я": " ", "a": [{"value":0.0,"name":"<Поле>"},{"value":"—","name":"<Поле>"},{"value":"","name":"<Поле>"}] }`)
	canonical := []byte("{\"a\":[{\"name\":\"<Поле>\",\"value\":0.0},{\"name\":\"<Поле>\",\"value\":\"—\"},{\"name\":\"<Поле>\",\"value\":\"\"}],\"я\":\"\u2028\"}")
	digest := sha256.Sum256(canonical)

	actual, err := protocol.PacketChecksum(input)
	if err != nil {
		t.Fatal(err)
	}
	if want := hex.EncodeToString(digest[:]); actual != want {
		t.Fatalf("checksum = %s, want %s", actual, want)
	}
	if _, err := protocol.PacketChecksum([]byte(`{"fields":[{"value":0,"value":1}]}`)); err == nil {
		t.Fatal("ambiguous packet with duplicate keys was accepted")
	}
}
