package internal

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"math/big"
	"strings"
	"testing"
)

func TestOnlyPushServicesAreCalled(t *testing.T) {
	for endpoint, ok := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc:def":            true,
		"https://updates.push.services.mozilla.com/wpush/v2/abc": true,
		"https://wns2-by3p.notify.windows.com/w/?token=abc":      true,
		"http://fcm.googleapis.com/fcm/send/abc":                 false,
		"https://fcm.googleapis.com.example.com/x":               false,
		"https://a.push.apple.com@10.0.0.1/x":                    false,
	} {
		if _, err := pushService(endpoint); (err == nil) != ok {
			t.Errorf("%q: %v", endpoint, err)
		}
	}
}

func TestAPushServiceCanCheckWhoSentAMessage(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	h, err := vapidHeader(key, "pub", "web.push.apple.com")
	token, _, _ := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=pub")
	dot := strings.LastIndex(token, ".")
	sum := sha256.Sum256([]byte(token[:dot]))
	sig, _ := b64.DecodeString(token[dot+1:])
	if err != nil || len(sig) != 64 || !ecdsa.Verify(&key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Errorf("%v: %s", err, h)
	}
}
