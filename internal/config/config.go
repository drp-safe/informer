// Package config lit la configuration du programme depuis l'environnement et,
// s'il existe, un fichier YAML.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/drp-safe/informer/internal/inventory"
)

// serviceAccountNamespaceFile contient le namespace du pod courant.
const serviceAccountNamespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

// DefaultConfigFile est lu s'il existe quand CONFIG_FILE n'est pas renseigné.
const DefaultConfigFile = "/etc/informer/config.yaml"

// Config regroupe les réglages du programme.
type Config struct {
	Namespace   string
	ReportURL   string
	ReportToken string
	HTTPTimeout time.Duration
	DryRun      bool
	// ConfigFile : fichier YAML effectivement lu, vide s'il n'y en a pas.
	ConfigFile string
	// Include et Exclude : noms d'images normalisés (inventory.NormalizeName).
	Include, Exclude []string
}

// fileConfig est le contenu du fichier YAML. Un champ inconnu est refusé : une
// faute de frappe dans une liste de filtrage ne doit pas passer inaperçue.
type fileConfig struct {
	Report struct {
		// BaseURL : URL de base du POST, ex. https://app.example.com.
		BaseURL string `json:"base_url"`
		// Path : complément ajouté à BaseURL, query comprise, ex.
		// /api/webhooks/image-inventory?system_id=…
		Path string `json:"path"`
	} `json:"report"`
	Images struct {
		// Exclude : images à ne jamais remonter.
		Exclude []string `json:"exclude"`
		// Include : si non vide, seules ces images sont remontées.
		Include []string `json:"include"`
	} `json:"images"`
}

// Load lit la configuration avec os.Getenv et os.ReadFile.
func Load() (Config, error) {
	return load(os.Getenv, readNamespaceFile, os.ReadFile)
}

func readNamespaceFile() string {
	b, err := os.ReadFile(serviceAccountNamespaceFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func load(getenv func(string) string, podNamespace func() string, readFile func(string) ([]byte, error)) (Config, error) {
	cfg := Config{
		Namespace:   strings.TrimSpace(getenv("TARGET_NAMESPACE")),
		ReportURL:   strings.TrimSpace(getenv("REPORT_URL")),
		ReportToken: strings.TrimSpace(getenv("REPORT_TOKEN")),
		HTTPTimeout: 30 * time.Second,
	}

	var err error
	if cfg.DryRun, err = boolEnv(getenv, "DRY_RUN"); err != nil {
		return cfg, err
	}
	allowInsecure, err := boolEnv(getenv, "REPORT_ALLOW_INSECURE")
	if err != nil {
		return cfg, err
	}
	if v := getenv("HTTP_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return cfg, fmt.Errorf("HTTP_TIMEOUT invalide %q : durée attendue, ex. 30s", v)
		}
		cfg.HTTPTimeout = d
	}

	if err := applyFile(&cfg, getenv, readFile); err != nil {
		return cfg, err
	}

	if cfg.Namespace == "" {
		cfg.Namespace = podNamespace()
	}
	if cfg.Namespace == "" {
		return cfg, errors.New("TARGET_NAMESPACE absent et namespace du pod illisible")
	}

	if cfg.DryRun {
		return cfg, nil
	}

	if cfg.ReportURL == "" {
		return cfg, errors.New("URL d'envoi obligatoire : report.base_url du fichier, ou REPORT_URL (ou DRY_RUN=true)")
	}
	u, err := url.Parse(cfg.ReportURL)
	if err != nil || u.Host == "" {
		return cfg, fmt.Errorf("REPORT_URL invalide : %q", cfg.ReportURL)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && allowInsecure) {
		return cfg, fmt.Errorf("REPORT_URL doit être en https (REPORT_ALLOW_INSECURE=true pour un test local)")
	}
	if cfg.ReportToken == "" {
		return cfg, errors.New("REPORT_TOKEN obligatoire")
	}
	return cfg, nil
}

func boolEnv(getenv func(string) string, name string) (bool, error) {
	v := getenv(name)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s invalide %q : true ou false attendu", name, v)
	}
	return b, nil
}

// applyFile lit le fichier YAML : celui de CONFIG_FILE, qui doit alors exister,
// ou à défaut DefaultConfigFile s'il existe.
func applyFile(cfg *Config, getenv func(string) string, readFile func(string) ([]byte, error)) error {
	path := strings.TrimSpace(getenv("CONFIG_FILE"))
	explicit := path != ""
	if !explicit {
		path = DefaultConfigFile
	}
	data, err := readFile(path)
	if err != nil {
		if !explicit && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("fichier de configuration %s : %w", path, err)
	}
	cfg.ConfigFile = path

	var fc fileConfig
	if err := yaml.UnmarshalStrict(data, &fc); err != nil {
		return fmt.Errorf("fichier de configuration %s : %w", path, err)
	}

	base := strings.TrimSpace(fc.Report.BaseURL)
	sub := strings.TrimSpace(fc.Report.Path)
	switch {
	case base != "" && cfg.ReportURL != "":
		return fmt.Errorf("URL d'envoi définie deux fois : report.base_url dans %s et REPORT_URL ; n'en garder qu'une", path)
	case base == "" && sub != "":
		return fmt.Errorf("%s : report.path sans report.base_url", path)
	case base != "":
		u, err := joinURL(base, sub)
		if err != nil {
			return fmt.Errorf("%s : %w", path, err)
		}
		cfg.ReportURL = u
	}

	if cfg.Include, err = normalizeList("images.include", fc.Images.Include); err != nil {
		return fmt.Errorf("%s : %w", path, err)
	}
	if cfg.Exclude, err = normalizeList("images.exclude", fc.Images.Exclude); err != nil {
		return fmt.Errorf("%s : %w", path, err)
	}
	excluded := map[string]bool{}
	for _, n := range cfg.Exclude {
		excluded[n] = true
	}
	var both []string
	for _, n := range cfg.Include {
		if excluded[n] {
			both = append(both, n)
		}
	}
	if len(both) > 0 {
		return fmt.Errorf("%s : image(s) à la fois dans images.include et images.exclude : %s", path, strings.Join(both, ", "))
	}
	return nil
}

// joinURL ajoute le complément sub (chemin et query éventuelle) à base.
func joinURL(base, sub string) (string, error) {
	b, err := url.Parse(base)
	if err != nil || b.Host == "" {
		return "", fmt.Errorf("report.base_url invalide : %q", base)
	}
	if sub == "" {
		return b.String(), nil
	}
	ref, err := url.Parse(sub)
	if err != nil || ref.Scheme != "" || ref.Host != "" || ref.Fragment != "" {
		return "", fmt.Errorf("report.path invalide : %q (chemin relatif à base_url, query permise)", sub)
	}
	u := b.JoinPath(ref.Path)
	switch {
	case ref.RawQuery == "":
	case u.RawQuery == "":
		u.RawQuery = ref.RawQuery
	default:
		u.RawQuery += "&" + ref.RawQuery
	}
	return u.String(), nil
}

// normalizeList valide, normalise, dédoublonne et trie une liste d'images.
func normalizeList(field string, names []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if err := inventory.ValidateName(n); err != nil {
			return nil, fmt.Errorf("%s : %w", field, err)
		}
		norm := inventory.NormalizeName(n)
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	sort.Strings(out)
	return out, nil
}
