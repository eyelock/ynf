package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/eyelock/ynf/internal/item"
	"github.com/eyelock/ynf/internal/policy"
	"github.com/eyelock/ynf/internal/runner"
	"github.com/eyelock/ynf/internal/store"
)

// The reasons an override is refused. They are stable: a client matches on them, never on the
// message.
const (
	ReasonVendorUnlisted   = "vendor_unlisted"   // the lane's vendors list does not hold the vendor
	ReasonKeyUnset         = "key_unset"         // a key the vendor lists is not set
	ReasonBadEffort        = "bad_effort"        // the effort is not low, medium or high
	ReasonBadModel         = "bad_model"         // the model is not a plain name
	ReasonNotYnhLane       = "not_ynh_lane"      // the lane does not run ynh
	ReasonOverrideConflict = "override_conflict" // an override and its clearing, together
)

// modelName is the lanes schema's pattern for a model, so one never reaches argv as a flag.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:-]*$`)

func refuseAs(reason, format string, args ...any) error {
	return &RefusedError{Reason: fmt.Sprintf(format, args...), Code: reason}
}

// An override is a document of its own, not a field of the item: start must be able to replace it
// while a run holds the item's lease, and writing the item then would end that run.
func overrideKey(itemKey string) string { return "override/" + itemKey }

// Override is what the last start that gave one asked for this item; the zero value is none.
func (e *Engine) Override(ctx context.Context, itemKey string) (item.Override, error) {
	var o item.Override
	doc, _, err := e.Store.Get(ctx, overrideKey(itemKey))
	if errors.Is(err, store.ErrNotFound) {
		return o, nil
	}
	if err != nil {
		return o, err
	}
	if err := json.Unmarshal(doc, &o); err != nil {
		return o, fmt.Errorf("override of %s: %w", itemKey, err)
	}
	return o, nil
}

// setOverride replaces the item's override as a whole; an empty one removes it.
func (e *Engine) setOverride(ctx context.Context, itemKey string, o item.Override) error {
	key := overrideKey(itemKey)
	var doc []byte
	if !o.Empty() {
		doc, _ = json.Marshal(o)
	}
	for range 5 {
		_, v, err := e.Store.Get(ctx, key)
		switch {
		case errors.Is(err, store.ErrNotFound):
			v = ""
		case err != nil:
			return err
		}
		switch {
		case doc != nil:
			_, err = e.Store.Put(ctx, key, doc, v)
		case v == "":
			return nil
		default:
			err = e.Store.Delete(ctx, key, v)
		}
		if !errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return fmt.Errorf("override of %s: too many concurrent updates", itemKey)
}

// withOverride is the lane as it runs for an item with override o: the lane as it is now, with
// what the override gives laid over it. It refuses what the lane no longer allows, and never
// falls back to the lane's own setting.
func withOverride(lane policy.Lane, o item.Override) (policy.Lane, error) {
	if o.Empty() {
		return lane, nil
	}
	if !lane.OnYnh() {
		return lane, refuseAs(ReasonNotYnhLane, "lane %s does not run ynh, so it takes no vendor, model or effort", lane.Name)
	}
	y := *lane.Run.Ynh
	if o.Vendor != "" {
		if _, ok := y.Vendors[o.Vendor]; !ok {
			if len(y.Vendors) == 0 {
				return lane, refuseAs(ReasonVendorUnlisted, "lane %s lists no vendors a ticket may use (run.ynh.vendors), so it cannot run %s", lane.Name, o.Vendor)
			}
			return lane, refuseAs(ReasonVendorUnlisted, "lane %s does not list vendor %s: its run.ynh.vendors are %s",
				lane.Name, o.Vendor, strings.Join(slices.Sorted(maps.Keys(y.Vendors)), ", "))
		}
		y.Vendor = o.Vendor
	}
	if o.Model != "" {
		y.Model = o.Model
	}
	if o.Effort != "" {
		y.Effort = o.Effort
	}
	lane.Run.Ynh = &y
	return lane, nil
}

// checkKeys refuses a vendor whose listed keys are not all set where ynf is running now.
func (e *Engine) checkKeys(lane policy.Lane, vendor string) error {
	if unset := e.unset(lane.Run.Ynh.Vendors[vendor].Env); len(unset) > 0 {
		return refuseAs(ReasonKeyUnset, "vendor %s needs %s, which is not set where ynf runs", vendor, strings.Join(unset, ", "))
	}
	return nil
}

// unset is the names with no value where ynf is running now.
func (e *Engine) unset(names []string) []string {
	getenv := e.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	var unset []string
	for _, name := range names {
		if getenv(name) == "" {
			unset = append(unset, name)
		}
	}
	return unset
}

// checkOverride is everything start refuses about an override before it creates or changes
// anything.
func (e *Engine) checkOverride(ctx context.Context, lane policy.Lane, o item.Override) error {
	if o.Effort != "" && !slices.Contains([]string{"low", "medium", "high"}, o.Effort) {
		return refuseAs(ReasonBadEffort, "effort %q: want low, medium or high", o.Effort)
	}
	if o.Model != "" && !modelName.MatchString(o.Model) {
		return refuseAs(ReasonBadModel, "model %q: want a plain name, of letters, digits and . _ / : -, not starting with a dash", o.Model)
	}
	effective, err := withOverride(lane, o)
	if err != nil {
		return err
	}
	// A lane that names no runner and has a command too runs whichever this host resolves to.
	if lane.Run.Runner == "" && lane.Run.Command != nil {
		if res, err := runner.Resolve(effective, e.HostYnh(ctx)); err == nil && res.Runner.Name() != "ynh" {
			return refuseAs(ReasonNotYnhLane, "lane %s runs its command here, not ynh, so it takes no vendor, model or effort", lane.Name)
		}
	}
	if o.Vendor != "" {
		return e.checkKeys(effective, o.Vendor)
	}
	return nil
}
