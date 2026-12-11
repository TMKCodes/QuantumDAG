package coinbasemanager

import (
	"bytes"
	"testing"

	"github.com/HoosatNetwork/HTND/v2/domain/consensus/model/externalapi"
)

// TestCoinbasePayloadRoundTrip pins that a serialized coinbase payload, including its entropy prefix, parses back to
// the blue score, subsidy and coinbase data it was built from, and that ModifyCoinbasePayload keeps the prefix.
func TestCoinbasePayloadRoundTrip(t *testing.T) {
	cm := &coinbaseManager{coinbasePayloadScriptPublicKeyMaxLength: 150}

	coinbaseData := &externalapi.DomainCoinbaseData{
		ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{0x51, 0x52, 0x53}, Version: 0},
		ExtraData:       []byte("extra"),
	}
	entropy := [lengthOfEntropy]byte{1, 2, 3, 4, 5, 6, 7, 8}

	payload, err := cm.serializeCoinbasePayload(12345, coinbaseData, 999, entropy)
	if err != nil {
		t.Fatalf("serialize failed: %v", err)
	}

	wantPayloadLen := prefixLength + lengthOfVersionScriptPubKey + lengthOfScriptPubKeyLength +
		len(coinbaseData.ScriptPublicKey.Script) + len(coinbaseData.ExtraData)
	if len(payload) != wantPayloadLen {
		t.Fatalf("payload length = %d, want %d", len(payload), wantPayloadLen)
	}

	check := func(payload []byte, want *externalapi.DomainCoinbaseData) {
		t.Helper()
		blueScore, gotData, subsidy, err := cm.ExtractCoinbaseDataBlueScoreAndSubsidy(
			&externalapi.DomainTransaction{Payload: payload})
		if err != nil {
			t.Fatalf("extract failed: %v", err)
		}
		if blueScore != 12345 {
			t.Errorf("blueScore = %d, want 12345", blueScore)
		}
		if subsidy != 999 {
			t.Errorf("subsidy = %d, want 999", subsidy)
		}
		if gotData.ScriptPublicKey.Version != want.ScriptPublicKey.Version {
			t.Errorf("scriptPubKey version = %d, want %d", gotData.ScriptPublicKey.Version, want.ScriptPublicKey.Version)
		}
		if !bytes.Equal(gotData.ScriptPublicKey.Script, want.ScriptPublicKey.Script) {
			t.Errorf("script = %x, want %x", gotData.ScriptPublicKey.Script, want.ScriptPublicKey.Script)
		}
		if !bytes.Equal(gotData.ExtraData, want.ExtraData) {
			t.Errorf("extraData = %q, want %q", gotData.ExtraData, want.ExtraData)
		}
	}
	check(payload, coinbaseData)

	modifiedData := &externalapi.DomainCoinbaseData{
		ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{0x61, 0x62}, Version: 0},
		ExtraData:       []byte("other extra"),
	}
	modified, err := ModifyCoinbasePayload(payload, modifiedData, cm.coinbasePayloadScriptPublicKeyMaxLength)
	if err != nil {
		t.Fatalf("modify failed: %v", err)
	}
	if !bytes.Equal(modified[:prefixLength], payload[:prefixLength]) {
		t.Fatalf("ModifyCoinbasePayload changed the prefix: %x, want %x", modified[:prefixLength], payload[:prefixLength])
	}
	check(modified, modifiedData)
}
