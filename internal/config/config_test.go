package config

import (
	"io/fs"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func podNS(ns string) func() string { return func() string { return ns } }

// noFile : aucun fichier de configuration, comme avant l'arrivée du YAML.
func noFile(string) ([]byte, error) { return nil, fs.ErrNotExist }

// files simule un système de fichiers ; un chemin absent vaut ErrNotExist.
func files(m map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if c, ok := m[p]; ok {
			return []byte(c), nil
		}
		return nil, fs.ErrNotExist
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(env(map[string]string{
		"REPORT_URL":   "https://api.example.com/images",
		"REPORT_TOKEN": "t",
	}), podNS("pra"), noFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Namespace != "pra" || cfg.HTTPTimeout != 30*time.Second || cfg.DryRun {
		t.Errorf("valeurs par défaut inattendues : %+v", cfg)
	}
}

func TestLoadTargetNamespaceOverridesPodNamespace(t *testing.T) {
	cfg, err := load(env(map[string]string{"TARGET_NAMESPACE": "pra-dev", "DRY_RUN": "true"}), podNS("informer"), noFile)
	if err != nil || cfg.Namespace != "pra-dev" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"url manquante":         {"REPORT_TOKEN": "t"},
		"jeton manquant":        {"REPORT_URL": "https://api.example.com"},
		"http refusé":           {"REPORT_URL": "http://api.example.com", "REPORT_TOKEN": "t"},
		"url sans hôte":         {"REPORT_URL": "https://", "REPORT_TOKEN": "t"},
		"délai invalide":        {"REPORT_URL": "https://a.b", "REPORT_TOKEN": "t", "HTTP_TIMEOUT": "abc"},
		"booléen invalide":      {"DRY_RUN": "oui"},
		"namespace introuvable": {"DRY_RUN": "true"},
	}
	for name, m := range cases {
		ns := "pra"
		if name == "namespace introuvable" {
			ns = ""
		}
		if _, err := load(env(m), podNS(ns), noFile); err == nil {
			t.Errorf("%s : erreur attendue", name)
		}
	}
}

func TestLoadAllowsHTTPWhenExplicit(t *testing.T) {
	_, err := load(env(map[string]string{
		"REPORT_URL": "http://localhost:8080", "REPORT_TOKEN": "t", "REPORT_ALLOW_INSECURE": "true",
	}), podNS("pra"), noFile)
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoadDryRunNeedsNoURLNorToken(t *testing.T) {
	cfg, err := load(env(map[string]string{"DRY_RUN": "1"}), podNS("pra"), noFile)
	if err != nil || !cfg.DryRun {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

const fullYAML = `
report:
  base_url: https://app.example.com/root/
  path: /api/webhooks/image-inventory?system_id=42
images:
  exclude:
    - busybox
    - ghcr.io/acme/debug
  include:
    - docker.io/library/postgres
    - ghcr.io/acme/app
    - ghcr.io/acme/app
`

func TestLoadFile(t *testing.T) {
	cfg, err := load(env(map[string]string{"REPORT_TOKEN": "t"}), podNS("pra"), files(map[string]string{DefaultConfigFile: fullYAML}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigFile != DefaultConfigFile {
		t.Errorf("ConfigFile = %q", cfg.ConfigFile)
	}
	if want := "https://app.example.com/root/api/webhooks/image-inventory?system_id=42"; cfg.ReportURL != want {
		t.Errorf("ReportURL = %q ; attendu %q", cfg.ReportURL, want)
	}
	// Normalisées, dédoublonnées, triées.
	if got := strings.Join(cfg.Include, ","); got != "docker.io/library/postgres,ghcr.io/acme/app" {
		t.Errorf("Include = %v", cfg.Include)
	}
	if got := strings.Join(cfg.Exclude, ","); got != "docker.io/library/busybox,ghcr.io/acme/debug" {
		t.Errorf("Exclude = %v", cfg.Exclude)
	}
}

func TestLoadExplicitConfigFile(t *testing.T) {
	cfg, err := load(env(map[string]string{"CONFIG_FILE": "/tmp/c.yaml", "DRY_RUN": "true"}), podNS("pra"),
		files(map[string]string{"/tmp/c.yaml": "images:\n  exclude: [busybox]\n"}))
	if err != nil || cfg.ConfigFile != "/tmp/c.yaml" || len(cfg.Exclude) != 1 {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestJoinURL(t *testing.T) {
	cases := []struct{ base, sub, want string }{
		{"https://h", "", "https://h"},
		{"https://h", "api/images", "https://h/api/images"},
		{"https://h/", "/api/images", "https://h/api/images"},
		{"https://h/root", "api?a=1", "https://h/root/api?a=1"},
		{"https://h/root?k=v", "api?a=1", "https://h/root/api?k=v&a=1"},
	}
	for _, c := range cases {
		got, err := joinURL(c.base, c.sub)
		if err != nil || got != c.want {
			t.Errorf("joinURL(%q, %q) = %q, %v ; attendu %q", c.base, c.sub, got, err, c.want)
		}
	}
}

func TestLoadFileErrors(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		yaml string
		want string
	}{
		"image dans les deux listes": {
			yaml: "images:\n  include: [postgres, nginx]\n  exclude: [docker.io/library/postgres]\n",
			want: "à la fois dans images.include et images.exclude : docker.io/library/postgres",
		},
		"tag inutile":              {yaml: "images:\n  exclude: [postgres:15]\n", want: "tag inutile"},
		"digest inutile":           {yaml: "images:\n  include: [\"postgres@sha256:ab\"]\n", want: "digest inutile"},
		"nom vide":                 {yaml: "images:\n  include: [\"\"]\n", want: "nom d'image vide"},
		"champ inconnu":            {yaml: "images:\n  exlude: [busybox]\n", want: "exlude"},
		"YAML invalide":            {yaml: "images: [", want: "config.yaml"},
		"URL deux fois":            {env: map[string]string{"REPORT_URL": "https://a.b"}, yaml: "report:\n  base_url: https://c.d\n", want: "définie deux fois"},
		"complément sans base":     {yaml: "report:\n  path: /api\n", want: "report.path sans report.base_url"},
		"complément absolu":        {yaml: "report:\n  base_url: https://a.b\n  path: https://c.d/api\n", want: "report.path invalide"},
		"base sans hôte":           {yaml: "report:\n  base_url: /api\n", want: "report.base_url invalide"},
		"base en http refusée":     {yaml: "report:\n  base_url: http://a.b\n", want: "https"},
		"fichier explicite absent": {env: map[string]string{"CONFIG_FILE": "/nulle/part.yaml"}, want: "/nulle/part.yaml"},
	}
	for name, c := range cases {
		e := map[string]string{"REPORT_TOKEN": "t"}
		for k, v := range c.env {
			e[k] = v
		}
		fsys := map[string]string{}
		if c.yaml != "" {
			fsys[DefaultConfigFile] = c.yaml
		}
		_, err := load(env(e), podNS("pra"), files(fsys))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s : erreur contenant %q attendue, obtenu %v", name, c.want, err)
		}
	}
}
