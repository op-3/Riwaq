// riwaq-release builds, signs and checks release manifests. The release workflow runs it; so can a person
// preparing a controlled release for tests.
//
//	riwaq-release keygen -id ID -out FILE         new signing key (private seed to FILE, mode 0600); prints the public key
//	riwaq-release build -def release/release.json -images images.json [-optional optional.json] -files DIR -commit SHA [-published RFC3339] -out FILE
//	riwaq-release sign -id ID -out FILE MANIFEST  signs with the key in $RIWAQ_SIGNING_KEY (base64 seed) or -key FILE
//	riwaq-release verify -keys "id=base64,…" MANIFEST SIGNATURE
//	riwaq-release sums -out SHA256SUMS FILE…      checksums of the release's files
//	riwaq-release package -manifest M -signature S -images TAR -out FILE.riwaq-offline.tar
package main

import (
	"archive/tar"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"riwaq/agent/release"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "build":
		err = build(os.Args[2:])
	case "sign":
		err = sign(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	case "sums":
		err = sums(os.Args[2:])
	case "package":
		err = pack(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "riwaq-release:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: riwaq-release keygen|build|sign|verify|sums|package …")
	os.Exit(2)
}

func keygen(args []string) error {
	f := flag.NewFlagSet("keygen", flag.ExitOnError)
	id, out := f.String("id", "", "key ID"), f.String("out", "", "file for the private key")
	f.Parse(args)
	if *id == "" || *out == "" {
		return errors.New("-id and -out are required")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n"); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	fmt.Printf("%s=%s\n", *id, base64.StdEncoding.EncodeToString(pub))
	return nil
}

// definition is the part of a manifest that people write (release/release.json); the build adds the rest.
type definition struct {
	Version      string                    `json:"version"`
	Channel      string                    `json:"channel"`
	UpgradeFrom  string                    `json:"upgradeFrom"`
	RestoresFrom string                    `json:"restoresFrom"`
	Recovery     string                    `json:"recovery"`
	Notes        map[string][]release.Note `json:"notes"`
	Requirements release.Requirements      `json:"requirements"`
	Catalog      []release.App             `json:"catalog"`
	Files        map[string]string         `json:"files"` // the name in the installation → the file in the repository
	Migrations   map[string]struct {
		Database string `json:"database"`
		Dir      string `json:"dir"`
	} `json:"migrations"`
}

var migration = regexp.MustCompile(`^([0-9]+)_[a-z0-9_]+\.sql$`)

func build(args []string) error {
	f := flag.NewFlagSet("build", flag.ExitOnError)
	defPath, images, files := f.String("def", "release/release.json", ""), f.String("images", "", "images.json from the image builds"), f.String("files", ".", "repository root")
	optional := f.String("optional", "", "optional.json: the images only some installations have, each with its app")
	commit, published, out := f.String("commit", "", ""), f.String("published", "", "RFC 3339; default now"), f.String("out", "", "")
	f.Parse(args)
	var def definition
	if err := readJSON(*defPath, &def); err != nil {
		return err
	}
	m := release.Manifest{Schema: release.Schema, Version: def.Version, Release: "v" + def.Version, Commit: *commit, Channel: def.Channel,
		Notes: def.Notes, UpgradeFrom: def.UpgradeFrom, RestoresFrom: def.RestoresFrom, Recovery: def.Recovery, Requirements: def.Requirements,
		Catalog: def.Catalog, Files: map[string]string{}, Published: time.Now().UTC().Truncate(time.Second)}
	if *published != "" {
		t, err := time.Parse(time.RFC3339, *published)
		if err != nil {
			return err
		}
		m.Published = t.UTC()
	}
	if err := readJSON(*images, &m.Components); err != nil {
		return err
	}
	for name, mig := range def.Migrations {
		c, ok := m.Components[name]
		if !ok {
			return fmt.Errorf("migrations for unknown component %s", name)
		}
		entries, err := os.ReadDir(filepath.Join(*files, mig.Dir))
		if err != nil {
			return err
		}
		latest := int64(0)
		for _, e := range entries {
			if g := migration.FindStringSubmatch(e.Name()); g != nil {
				n, _ := strconv.ParseInt(g[1], 10, 64)
				latest = max(latest, n)
			}
		}
		c.Migrations = &release.Migrations{Database: mig.Database, Latest: latest}
		m.Components[name] = c
	}
	for name, source := range def.Files {
		b, err := os.ReadFile(filepath.Join(*files, filepath.FromSlash(source)))
		if err != nil {
			return err
		}
		m.Files[name] = string(b)
	}
	if *optional != "" {
		var o map[string]release.Optional
		if err := readJSON(*optional, &o); err != nil {
			return err
		}
		line, err := json.Marshal(o)
		if err != nil {
			return err
		}
		empty := release.OptionalLine + "{}\n"
		if strings.Count(m.Files["compose.yaml"], empty) != 1 {
			return errors.New("compose.yaml has no empty line for the optional images")
		}
		m.Files["compose.yaml"] = strings.Replace(m.Files["compose.yaml"], empty, release.OptionalLine+string(line)+"\n", 1)
	}
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	// The manifest must pass the same checks the Agent makes; signing it with a throwaway key proves it.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sig, _ := release.Sign(body, "check", priv)
	if _, err := release.Verify(body, sig, []release.Key{{ID: "check", Public: pub}}, time.Now()); err != nil {
		return err
	}
	return os.WriteFile(*out, append(body, '\n'), 0o644)
}

func sign(args []string) error {
	f := flag.NewFlagSet("sign", flag.ExitOnError)
	id, keyFile, out := f.String("id", "", "key ID"), f.String("key", "", "private key file (default: $RIWAQ_SIGNING_KEY)"), f.String("out", "", "")
	f.Parse(args)
	if f.NArg() != 1 || *id == "" || *out == "" {
		return errors.New("usage: sign -id ID -out FILE MANIFEST")
	}
	seed := os.Getenv("RIWAQ_SIGNING_KEY")
	if *keyFile != "" {
		b, err := os.ReadFile(*keyFile)
		if err != nil {
			return err
		}
		seed = string(b)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(seed))
	if err != nil || len(raw) != ed25519.SeedSize {
		return errors.New("no signing key: set RIWAQ_SIGNING_KEY or -key")
	}
	body, err := os.ReadFile(f.Arg(0))
	if err != nil {
		return err
	}
	sig, err := release.Sign(body, *id, ed25519.NewKeyFromSeed(raw))
	if err != nil {
		return err
	}
	return os.WriteFile(*out, append(sig, '\n'), 0o644)
}

func verify(args []string) error {
	f := flag.NewFlagSet("verify", flag.ExitOnError)
	keys := f.String("keys", "", "trusted keys")
	f.Parse(args)
	if f.NArg() != 2 {
		return errors.New("usage: verify -keys KEYS MANIFEST SIGNATURE")
	}
	k, err := release.ParseKeys(*keys)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(f.Arg(0))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(f.Arg(1))
	if err != nil {
		return err
	}
	m, err := release.Verify(body, sig, k, time.Now())
	if err != nil {
		return err
	}
	fmt.Printf("Riwaq %s (%s), commit %s, published %s: signature valid\n", m.Version, m.Channel, m.Commit, m.Published.Format(time.RFC3339))
	return nil
}

func sums(args []string) error {
	f := flag.NewFlagSet("sums", flag.ExitOnError)
	out := f.String("out", "SHA256SUMS", "")
	f.Parse(args)
	var lines []string
	for _, name := range f.Args() {
		file, err := os.Open(name)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, file)
		file.Close()
		if err != nil {
			return err
		}
		lines = append(lines, hex.EncodeToString(h.Sum(nil))+"  "+filepath.Base(name))
	}
	slices.Sort(lines)
	return os.WriteFile(*out, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// pack writes an offline package: the manifest, its signature and the images as `docker save` wrote them. The
// Agent trusts nothing in it but what the signed manifest names.
func pack(args []string) error {
	f := flag.NewFlagSet("package", flag.ExitOnError)
	manifest, signature, images, out := f.String("manifest", "", ""), f.String("signature", "", ""), f.String("images", "", ""), f.String("out", "", "")
	f.Parse(args)
	if !strings.HasSuffix(*out, release.PackageSuffix) {
		return fmt.Errorf("the package's name must end in %s", release.PackageSuffix)
	}
	file, err := os.Create(*out)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(file)
	for _, part := range []struct{ name, path string }{{release.ManifestAsset, *manifest}, {release.SignatureAsset, *signature}, {"images.tar", *images}} {
		src, err := os.Open(part.path)
		if err != nil {
			return err
		}
		info, err := src.Stat()
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: part.name, Mode: 0o644, Size: info.Size(), ModTime: info.ModTime(), Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			return err
		}
		if _, err := io.Copy(tw, src); err != nil {
			return err
		}
		src.Close()
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return file.Close()
}

func readJSON(path string, into any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
