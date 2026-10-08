package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

// runTransform handles `transform profile <file.xml>`: it prints the create body on stdout
// and the problems on stderr. It never calls the cloud; codes resolve against --catalogue.
// Exit 1 when a problem blocks posting.
func runTransform(args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "profile" {
		fmt.Fprintln(stderr, "usage: oxi2ohip transform profile <file.xml>  (reservation comes in phase 5)")
		return exitError
	}
	fs := newFlagSet("transform profile", g, stderr)
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: oxi2ohip transform profile <file.xml>")
		return exitError
	}

	opt, profile, err := loadProfileInput(fs.Arg(0), g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "transform:", err)
		return exitError
	}
	body, problems := transform.Profile(profile, opt)
	for _, p := range problems {
		code := ""
		if p.Code != "" {
			code = fmt.Sprintf(" [%s]", p.Code)
		}
		fmt.Fprintf(stderr, "%s: %s%s: %s\n", p.Severity, p.Field, code, p.Problem)
	}
	if body == nil {
		return exitProblems
	}
	if err := writeJSON(stdout, body); err != nil {
		fmt.Fprintln(stderr, "transform:", err)
		return exitError
	}
	if transform.HasErrors(problems) {
		return exitProblems
	}
	return exitOK
}

// loadProfileInput gathers what the pure transformer needs: the parsed XML, mapping files,
// catalogue snapshot (optional), settings, hotel ID and time zone.
func loadProfileInput(path string, g *globals, stderr io.Writer) (transform.ProfileOptions, *oxi.Profile, error) {
	var opt transform.ProfileOptions
	f, err := oxi.ParseFile(path)
	if err != nil {
		return opt, nil, err
	}
	if f.Kind != oxi.KindProfile {
		return opt, nil, fmt.Errorf("%s is a %s file, not a profile", path, f.Kind)
	}
	settings, err := config.LoadSettings(g.settings)
	if err != nil {
		return opt, nil, err
	}
	set, err := mapping.Load(g.mapping)
	if err != nil {
		return opt, nil, err
	}
	for _, p := range set.Problems {
		fmt.Fprintf(stderr, "warning: mapping %s not loaded: %s\n", p.File, p.Problem)
	}
	var cat *catalogue.Catalogue
	if g.catalogue != "" {
		if cat, err = catalogue.Read(g.catalogue); err != nil {
			return opt, nil, err
		}
	} else {
		fmt.Fprintln(stderr, "warning: no --catalogue: codes resolve through explicit mappings only")
	}
	loc, err := settings.Location()
	if err != nil {
		return opt, nil, err
	}
	hotel, err := hotelID(g.env, f.Profile, stderr)
	if err != nil {
		return opt, nil, err
	}
	opt = transform.ProfileOptions{
		Resolver:            transform.Resolver{Mapping: set, Catalogue: cat, UseDefault: settings.UseDefaultMappingValue},
		HotelID:             hotel,
		Location:            loc,
		LastNameAllCapitals: settings.LastNameAllCapitals,
	}
	return opt, f.Profile, nil
}

// hotelID is the target hotel from .env. Without a .env file (transform is an offline
// command) it falls back to the V5 resort code of the profile and says so.
func hotelID(envPath string, p *oxi.Profile, stderr io.Writer) (string, error) {
	cfg, _, err := config.Load(envPath)
	if err == nil {
		return cfg.HotelID, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	resort := strings.TrimSpace(p.Resort)
	if resort == "" {
		return "", fmt.Errorf("no %s file and no mfResort in the profile: hotel ID unknown", envPath)
	}
	fmt.Fprintf(stderr, "warning: no %s file: using the V5 resort %s as hotel ID\n", envPath, resort)
	return resort, nil
}
