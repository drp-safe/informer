package inventory

import (
	"reflect"
	"testing"
)

func TestNormalizeName(t *testing.T) {
	cases := map[string]string{
		"postgres":                         "docker.io/library/postgres",
		"library/postgres":                 "docker.io/library/postgres",
		"docker.io/postgres":               "docker.io/library/postgres",
		"index.docker.io/library/postgres": "docker.io/library/postgres",
		"bitnami/redis":                    "docker.io/bitnami/redis",
		"ghcr.io/Acme/App":                 "ghcr.io/acme/app",
		"registry:5000/app":                "registry:5000/app",
		"localhost/app":                    "localhost/app",
		" quay.io/x/y ":                    "quay.io/x/y",
	}
	for in, want := range cases {
		if got := NormalizeName(in); got != want {
			t.Errorf("NormalizeName(%q) = %q ; attendu %q", in, got, want)
		}
	}
}

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"postgres", "registry:5000/app", "ghcr.io/acme/app"} {
		if err := ValidateName(ok); err != nil {
			t.Errorf("%q refusé : %v", ok, err)
		}
	}
	for _, ko := range []string{"", "  ", "postgres:15", "registry:5000/app:1", "app@sha256:ab"} {
		if ValidateName(ko) == nil {
			t.Errorf("%q accepté", ko)
		}
	}
}

func TestFilter(t *testing.T) {
	images := []Image{
		{Image: "busybox", Tag: "1.36"},
		{Image: "ghcr.io/acme/app", Tag: "1.0"},
		{Image: "ghcr.io/acme/app", Tag: "1.1"},
		{Image: "postgres", Tag: "15"},
	}

	// Sans liste : tout passe.
	kept, removed, missing := Filter(images, nil, nil)
	if len(kept) != 4 || removed != 0 || missing != nil {
		t.Errorf("sans filtre : %v %d %v", kept, removed, missing)
	}

	// Exclusion seule, nom écrit sous une autre forme que dans le pod ; tous
	// les tags de l'image sont concernés.
	kept, removed, _ = Filter(images, nil, []string{NormalizeName("docker.io/library/busybox"), NormalizeName("ghcr.io/acme/app")})
	if want := []Image{{Image: "postgres", Tag: "15"}}; !reflect.DeepEqual(kept, want) || removed != 3 {
		t.Errorf("exclusion : %v, %d écartées", kept, removed)
	}

	// Restriction : seules les images listées ; une entrée absente est signalée.
	kept, removed, missing = Filter(images, []string{NormalizeName("ghcr.io/acme/app"), NormalizeName("nginx")}, nil)
	if len(kept) != 2 || kept[0].Tag != "1.0" || removed != 2 || !reflect.DeepEqual(missing, []string{"docker.io/library/nginx"}) {
		t.Errorf("restriction : %v, %d écartées, absentes %v", kept, removed, missing)
	}

	// Les deux : restriction puis exclusion.
	kept, _, _ = Filter(images, []string{NormalizeName("postgres"), NormalizeName("busybox")}, []string{NormalizeName("ghcr.io/acme/app")})
	if len(kept) != 2 || kept[0].Image != "busybox" || kept[1].Image != "postgres" {
		t.Errorf("restriction + exclusion : %v", kept)
	}
}
