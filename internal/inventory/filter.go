package inventory

import (
	"fmt"
	"strings"
)

// NormalizeName ramène un nom d'image (sans tag) à sa forme complète, pour que
// `postgres`, `library/postgres` et `docker.io/library/postgres` désignent la
// même image : un pod et un fichier de configuration ne l'écrivent pas
// forcément de la même façon.
func NormalizeName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	first, rest, hasSlash := strings.Cut(name, "/")
	// Le premier segment n'est un registre que s'il ressemble à un hôte.
	if !hasSlash || !(strings.ContainsAny(first, ".:") || first == "localhost") {
		first, rest = "docker.io", name
	}
	if first == "index.docker.io" || first == "registry-1.docker.io" {
		first = "docker.io"
	}
	if first == "docker.io" && !strings.Contains(rest, "/") {
		rest = "library/" + rest
	}
	return first + "/" + rest
}

// ValidateName vérifie une entrée de liste de filtrage : un nom d'image seul,
// le filtrage ne portant jamais sur le tag.
func ValidateName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("nom d'image vide")
	}
	if strings.Contains(name, "@") {
		return fmt.Errorf("%q : digest inutile, le filtrage porte sur le nom de l'image", name)
	}
	if strings.LastIndex(name, ":") > strings.LastIndex(name, "/") {
		return fmt.Errorf("%q : tag inutile, le filtrage porte sur le nom de l'image", name)
	}
	return nil
}

// Filter garde les images de include (toutes si include est vide), puis retire
// celles de exclude. Les deux listes sont des noms normalisés. missing liste
// les entrées de include absentes du namespace, souvent une faute de frappe.
func Filter(images []Image, include, exclude []string) (kept []Image, removed int, missing []string) {
	inc := toSet(include)
	exc := toSet(exclude)
	found := map[string]bool{}
	kept = make([]Image, 0, len(images))
	for _, img := range images {
		name := NormalizeName(img.Image)
		if len(inc) > 0 && !inc[name] || exc[name] {
			removed++
			continue
		}
		found[name] = true
		kept = append(kept, img)
	}
	for _, name := range include {
		if !found[name] {
			missing = append(missing, name)
		}
	}
	return kept, removed, missing
}

func toSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return set
}
