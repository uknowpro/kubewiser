package analyze

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

type storageInventory struct {
	claims  map[string]map[string]any
	classes map[string]map[string]any
	volumes map[string]map[string]any
}

type statefulClaimTemplate struct {
	prefix          string
	claim           map[string]any
	start, replicas int64
	confirmed       int64
	claims          map[string]statefulClaim
	issue           string
}

type statefulClaim struct {
	object   map[string]any
	expected bool
}

func indexStatefulClaims(ctx context.Context, set manifest.Set, namespace string, storage storageInventory) (map[string]*statefulClaimTemplate, error) {
	sets := platformIndex(set, "StatefulSet", "apps/v1", namespace)
	templates := map[string]*statefulClaimTemplate{}
	prefixes := map[string]*statefulClaimTemplate{}
	for id, set := range sets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resource := "apps/v1/StatefulSet/" + id
		if set == nil {
			templates[resource] = &statefulClaimTemplate{issue: "duplicate StatefulSet declarations"}
			continue
		}
		spec := manifest.Map(set["spec"])
		claims := manifest.Slice(spec["volumeClaimTemplates"])
		if len(claims) == 0 {
			continue
		}
		var scale struct {
			Replicas *int32 `json:"replicas"`
			Ordinals struct {
				Start int32 `json:"start"`
			} `json:"ordinals"`
		}
		if !typed(spec, &scale) || scale.Ordinals.Start < 0 || scale.Replicas != nil && *scale.Replicas < 0 {
			templates[resource] = &statefulClaimTemplate{issue: "invalid StatefulSet replica or ordinal declaration"}
			continue
		}
		replicas := int64(1)
		if scale.Replicas != nil {
			replicas = int64(*scale.Replicas)
		}
		ns, name, _ := strings.Cut(id, "/")
		for i, item := range claims {
			claim := manifest.Map(item)
			templateName := manifest.String(manifest.Map(claim["metadata"]), "name")
			if templateName == "" || manifest.Map(claim["spec"]) == nil {
				key := fmt.Sprintf("%s#volumeClaimTemplates/%d", resource, i)
				templates[key] = &statefulClaimTemplate{issue: "missing name or spec in supplied claim template"}
				continue
			}
			key := resource + "#" + templateName
			if existing := templates[key]; existing != nil {
				existing.issue = "duplicate StatefulSet claim templates"
				continue
			}
			template := &statefulClaimTemplate{prefix: ns + "/" + templateName + "-" + name, claim: claim,
				start: int64(scale.Ordinals.Start), replicas: replicas, claims: map[string]statefulClaim{}}
			templates[key] = template
			if other, exists := prefixes[template.prefix]; exists {
				template.issue = "generated PVC name prefix is shared by several templates"
				if other != nil {
					other.issue = template.issue
				}
				prefixes[template.prefix] = nil
			} else {
				prefixes[template.prefix] = template
			}
		}
	}
	for id, claim := range storage.claims {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dash := strings.LastIndexByte(id, '-')
		if dash < 0 {
			continue
		}
		template := prefixes[id[:dash]]
		if template == nil || template.issue != "" {
			continue
		}
		ordinal, err := strconv.ParseInt(id[dash+1:], 10, 64)
		if err != nil || ordinal < 0 || strconv.FormatInt(ordinal, 10) != id[dash+1:] {
			continue
		}
		expected := ordinal >= template.start && ordinal < template.start+template.replicas
		template.claims[id] = statefulClaim{object: claim, expected: expected}
		if expected && claim != nil {
			template.confirmed++
		}
	}
	return templates, nil
}

func statefulStorageRows(ctx context.Context, before, after manifest.Set, namespace string, old, next storageInventory, classMappings map[string]string) ([]MatrixRow, error) {
	current, err := indexStatefulClaims(ctx, before, namespace, old)
	if err != nil {
		return nil, err
	}
	target, err := indexStatefulClaims(ctx, after, namespace, next)
	if err != nil {
		return nil, err
	}
	keys := slices.Concat(slices.Sorted(maps.Keys(current)), slices.Sorted(maps.Keys(target)))
	slices.Sort(keys)
	var rows []MatrixRow
	for _, resource := range slices.Compact(keys) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		left, right := current[resource], target[resource]
		row := MatrixRow{Topic: "statefulset-storage", Resource: resource, Current: statefulTemplateSummary(left, old),
			Target: statefulTemplateSummary(right, next), Status: "review_required", Evidence: "StatefulSet claim template and supplied PVC names",
			Action: "Verify target claim binding and retained data for the desired Pod ordinals"}
		if left == nil || right == nil || left.issue != "" || right.issue != "" || right.confirmed < right.replicas || left.confirmed < left.replicas {
			row.Status = "input_missing"
		}
		if left != nil && right != nil {
			from, to := claimStorageClass(left.claim), claimStorageClass(right.claim)
			if want := classMappings[from]; want != "" && want != to && left.issue == "" && right.issue == "" {
				row.Status = "action_required"
				row.Evidence += " · target template differs from explicit StorageClass mapping"
			}
			if changes := storageClaimChanges(left.claim, right.claim, storageInventory{classes: old.classes},
				storageInventory{classes: next.classes}); len(changes) > 0 {
				row.Evidence += " · " + strings.Join(changes, " · ")
			}
		}
		rows = append(rows, row)
		claimSides := [2]map[string]statefulClaim{}
		if left != nil {
			claimSides[0] = left.claims
		}
		if right != nil {
			claimSides[1] = right.claims
		}
		ids := slices.Concat(slices.Sorted(maps.Keys(claimSides[0])), slices.Sorted(maps.Keys(claimSides[1])))
		slices.Sort(ids)
		for _, id := range slices.Compact(ids) {
			currentClaim, targetClaim := claimSides[0][id], claimSides[1][id]
			detail := MatrixRow{Topic: "statefulset-storage", Resource: resource + " · " + id,
				Current: statefulClaimSummary(id, currentClaim, left, old), Target: statefulClaimSummary(id, targetClaim, right, next),
				Status: "review_required", Evidence: "supplied PVC associated by generated claim name",
				Action: "Verify claim ownership and the target PV and CSI driver"}
			if claimVolumeConflict(id, currentClaim.object, old.volumes) || claimVolumeConflict(id, targetClaim.object, next.volumes) {
				detail.Status = "action_required"
				detail.Evidence += " · supplied PersistentVolume claimRef conflicts with its referenced PVC"
			} else if missing := unsupportedClaimAccessModes(targetClaim.object, next.volumes); len(missing) > 0 {
				detail.Status = "action_required"
				detail.Evidence += " · target PV lacks requested access modes " + strings.Join(missing, ", ")
			} else if claimVolumeName(currentClaim.object) == "" || claimVolumeName(targetClaim.object) == "" ||
				claimVolumeMissing(currentClaim.object, old.volumes) || claimVolumeMissing(targetClaim.object, next.volumes) {
				detail.Status = "input_missing"
			}
			rows = append(rows, detail)
		}
	}
	return rows, nil
}

func statefulTemplateSummary(template *statefulClaimTemplate, storage storageInventory) string {
	if template == nil {
		return "claim template missing from supplied input"
	}
	if template.issue != "" {
		return template.issue
	}
	summary := storageSummary(template.claim, storage.classes, nil)
	if template.replicas == 0 {
		return summary + " · zero desired replicas"
	}
	return fmt.Sprintf("%s · desired ordinals %d–%d · supplied %d of %d expected claims", summary,
		template.start, template.start+template.replicas-1, template.confirmed, template.replicas)
}

func statefulClaimSummary(id string, claim statefulClaim, template *statefulClaimTemplate, storage storageInventory) string {
	if claim.object == nil {
		return "claim missing or ambiguous in supplied input"
	}
	summary := id + " · " + storageSummary(claim.object, storage.classes, storage.volumes)
	if claimVolumeName(claim.object) == "" || claimVolumeMissing(claim.object, storage.volumes) {
		summary += " · bound PV evidence unavailable"
	}
	if !claim.expected {
		summary += " · outside desired ordinals"
	}
	if templateClass := claimStorageClass(template.claim); templateClass != "" && claimStorageClass(claim.object) != "" &&
		templateClass != claimStorageClass(claim.object) {
		summary += " · supplied claim class differs from the template"
	}
	return summary
}

func claimStorageClass(pvc map[string]any) string {
	return manifest.String(manifest.Map(pvc["spec"]), "storageClassName")
}

func claimVolumeName(pvc map[string]any) string {
	return manifest.String(manifest.Map(pvc["spec"]), "volumeName")
}

func claimVolumeMissing(pvc map[string]any, volumes map[string]map[string]any) bool {
	volume := claimVolumeName(pvc)
	return volume != "" && volumes[volume] == nil
}

func claimVolumeConflict(id string, pvc map[string]any, volumes map[string]map[string]any) bool {
	volume := claimVolumeName(pvc)
	ref := manifest.Map(manifest.At(volumes[volume], "spec", "claimRef"))
	ns, name, _ := strings.Cut(id, "/")
	refNS, refName := manifest.String(ref, "namespace"), manifest.String(ref, "name")
	claimUID, _ := manifest.At(pvc, "metadata", "uid").(string)
	refUID := manifest.String(ref, "uid")
	return refNS != "" && refNS != ns || refName != "" && refName != name || claimUID != "" && refUID != "" && claimUID != refUID
}
