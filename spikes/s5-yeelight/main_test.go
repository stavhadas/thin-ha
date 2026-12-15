package main

import (
	"encoding/hex"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestEncodeMatchesPython builds the same miIO packet in Python (cryptography's
// AES) and compares bytes, so the codec doesn't only agree with itself.
func TestEncodeMatchesPython(t *testing.T) {
	token, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	m := &miioClient{token: token, did: 645878596}
	body := []byte(`{"id":1001,"method":"miIO.info","params":[]}`)
	got := hex.EncodeToString(m.encode(body, 0x1234))

	py := `
import hashlib,struct,sys
from cryptography.hazmat.primitives.ciphers import Cipher,algorithms,modes
from cryptography.hazmat.primitives import padding
tok=bytes.fromhex("00112233445566778899aabbccddeeff")
key=hashlib.md5(tok).digest(); iv=hashlib.md5(key+tok).digest()
p=padding.PKCS7(128).padder(); data=p.update(sys.argv[1].encode())+p.finalize()
e=Cipher(algorithms.AES(key),modes.CBC(iv)).encryptor(); enc=e.update(data)+e.finalize()
hdr=struct.pack(">HHIII",0x2131,32+len(enc),0,645878596,0x1234)
print((hdr+hashlib.md5(hdr+tok+enc).digest()+enc).hex())
`
	out, err := exec.Command("python", "-c", py, string(body)).Output()
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skipf("python with cryptography not available: %v", err)
	}
	if want := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("packet mismatch\n go %s\n py %s", got, want)
	}
}

func TestSplitNM(t *testing.T) {
	got := splitNM(`my\:wifi:802-11-wireless:wlan0`)
	if len(got) != 3 || got[0] != "my:wifi" || got[2] != "wlan0" {
		t.Fatalf("splitNM = %q", got)
	}
}

func TestRedactJSON(t *testing.T) {
	got := string(redactJSON([]byte(`{"life":23,"token":"b1d033a8057af7429a9d7502a18eefb3","x":1}`)))
	if got != `{"life":23,"token":"b1d0…redacted","x":1}` {
		t.Fatal(got)
	}
}
