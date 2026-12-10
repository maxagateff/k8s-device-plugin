// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/validate/content"
)

// NewResourceNameWithPrefix constructs an extended resource name using an
// explicit domain and a lowercase DNS-compatible name. It also validates the
// quota resource name, as required by Kubernetes extended resource semantics.
func NewResourceNameWithPrefix(prefix, name string) (ResourceName, error) {
	if errs := content.IsDNS1123Subdomain(prefix); len(errs) != 0 {
		return "", fmt.Errorf("invalid resource prefix %q: %s", prefix, strings.Join(errs, "; "))
	}
	if errs := content.IsDNS1123Subdomain(name); len(errs) != 0 {
		return "", fmt.Errorf("invalid resource name %q: %s", name, strings.Join(errs, "; "))
	}

	qualifiedName := prefix + "/" + name
	if strings.Contains(qualifiedName, corev1.ResourceDefaultNamespacePrefix) ||
		strings.HasPrefix(qualifiedName, corev1.DefaultResourceRequestsPrefix) {
		return "", fmt.Errorf("reserved extended resource name %q", qualifiedName)
	}
	if errs := content.IsLabelKey(corev1.DefaultResourceRequestsPrefix + qualifiedName); len(errs) != 0 {
		return "", fmt.Errorf("invalid extended resource name %q: %s", qualifiedName, strings.Join(errs, "; "))
	}

	return ResourceName(qualifiedName), nil
}
