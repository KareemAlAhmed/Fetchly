// signfeed makes and signs Fetchly's update feed (latest.json).
//
// The feed says which version is newest and where its update is, with the
// update's size and SHA-256. It is signed with an ECDSA P-256 key kept in
// keys\update-signing-key.pem, which never ships; Fetchly holds the public key
// (Services\AppUpdater.cs) and refuses a feed whose signature does not verify,
// so a changed feed or a changed update is never installed.
//
//	signfeed -genkey -key keys\update-signing-key.pem       make the key once; prints the public key
//	signfeed -key keys\update-signing-key.pem -exe out\Fetchly-Update-1.0.30.exe -version 1.0.30 -min-from 1.0.13 -out out\latest.json
//	signfeed -verify -pub <base64> -in out\latest.json      check a feed
//
// latest.json: {"feed": base64(inner JSON), "sig": base64(ASN.1 ECDSA signature of SHA-256(inner JSON))}.
// The inner JSON: {"version","file","size","sha256","min_from","published","notes"}.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

type feed struct {
	Version   string `json:"version"`
	File      string `json:"file"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	MinFrom   string `json:"min_from"`
	Published string `json:"published"`
	Notes     string `json:"notes,omitempty"`
}

type signed struct {
	Feed string `json:"feed"`
	Sig  string `json:"sig"`
}

func main() {
	genkey := flag.Bool("genkey", false, "make a new signing key at -key (never overwrites)")
	keyPath := flag.String("key", "", "the signing key (PEM, PKCS#8)")
	exe := flag.String("exe", "", "the update to describe")
	version := flag.String("version", "", "its version")
	minFrom := flag.String("min-from", "", "the oldest installed version it updates")
	notes := flag.String("notes", "", "what is new, shown to the user")
	out := flag.String("out", "", "where to write latest.json")
	verify := flag.Bool("verify", false, "check -in against -pub")
	pub := flag.String("pub", "", "public key (base64 SubjectPublicKeyInfo)")
	in := flag.String("in", "", "a latest.json to check")
	flag.Parse()

	var err error
	switch {
	case *genkey:
		err = makeKey(*keyPath)
	case *verify:
		err = check(*pub, *in)
	default:
		err = sign(*keyPath, *exe, *version, *minFrom, *notes, *out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "signfeed:", err)
		os.Exit(1)
	}
}

func makeKey(path string) error {
	if path == "" {
		return errors.New("-key is required")
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s exists: a new key would stop every installed Fetchly from accepting updates", path)
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return err
	}
	spki, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(spki))
	return nil
}

func loadKey(path string) (*ecdsa.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("the key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok || ek.Curve != elliptic.P256() {
		return nil, errors.New("the key is not ECDSA P-256")
	}
	return ek, nil
}

func sign(keyPath, exe, version, minFrom, notes, out string) error {
	if keyPath == "" || exe == "" || version == "" || minFrom == "" || out == "" {
		return errors.New("-key, -exe, -version, -min-from and -out are required")
	}
	k, err := loadKey(keyPath)
	if err != nil {
		return err
	}
	f, err := os.Open(exe)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return err
	}
	inner, _ := json.Marshal(feed{
		Version: version, File: filepath.Base(exe), Size: n, SHA256: hex.EncodeToString(h.Sum(nil)),
		MinFrom: minFrom, Published: time.Now().UTC().Format("2006-01-02"), Notes: notes,
	})
	sum := sha256.Sum256(inner)
	sig, err := ecdsa.SignASN1(rand.Reader, k, sum[:])
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(signed{Feed: base64.StdEncoding.EncodeToString(inner), Sig: base64.StdEncoding.EncodeToString(sig)}, "", "  ")
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		return err
	}
	spki, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	fmt.Printf("Signed %s: %s (%d bytes)\n", out, string(inner), n)
	return check(base64.StdEncoding.EncodeToString(spki), out)
}

func check(pubB64, in string) error {
	der, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil {
		return err
	}
	pk, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return err
	}
	ek, ok := pk.(*ecdsa.PublicKey)
	if !ok {
		return errors.New("not an ECDSA public key")
	}
	b, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	var s signed
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	inner, err := base64.StdEncoding.DecodeString(s.Feed)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(s.Sig)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(inner)
	if !ecdsa.VerifyASN1(ek, sum[:], sig) {
		return errors.New("the signature does not match")
	}
	fmt.Println("The signature checks out.")
	return nil
}
