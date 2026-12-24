package policy

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// vendorProblems is every ynh lane whose vendors list does not hold the lane's own vendor, and the
// same as errors.
func (f *File) vendorProblems() (problems []Problem, errs []error) {
	for _, name := range f.Names() {
		l := f.Lanes[name]
		if !l.OnYnh() || len(l.Run.Ynh.Vendors) == 0 {
			continue
		}
		y := l.Run.Ynh
		listed := strings.Join(slices.Sorted(maps.Keys(y.Vendors)), ", ")
		var code, msg string
		switch _, ok := y.Vendors[y.Vendor]; {
		case y.Vendor == "":
			code = CodeVendorUnnamed
			msg = fmt.Sprintf("run.ynh.vendors lists %s, so the lane's own vendor must be named: set run.ynh.vendor or defaults.ynh.vendor to one of them", listed)
		case !ok:
			code = CodeVendorUnlisted
			msg = fmt.Sprintf("the lane's vendor %s is not in run.ynh.vendors (%s): add it there or name one that is", y.Vendor, listed)
		default:
			continue
		}
		errs = append(errs, fmt.Errorf("lane %s: %s", name, msg))
		problems = append(problems, Problem{Code: code, Path: Pointer("lanes", name, "run", "ynh", "vendor"), Message: msg})
	}
	return problems, errs
}

// VendorNotes is a note for each lane on ynh that names no vendor, on the lane or in defaults.ynh.
func (f *File) VendorNotes() []Problem {
	out := []Problem{}
	for _, name := range f.Names() {
		if l := f.Lanes[name]; l.OnYnh() && l.Run.Ynh.Vendor == "" {
			out = append(out, Problem{CodeVendorNotSet, Pointer("lanes", name, "run", "ynh", "vendor"), NoVendorNote})
		}
	}
	return out
}
