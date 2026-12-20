package catalog

import (
	"cmp"
	"strconv"
	"strings"
)

func versionsMatch(a, b string) bool {
	na := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a), "v"))
	nb := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(b), "v"))
	return na != "" && na == nb
}

// CompareVersionsDesc orders semantic-like version strings newest-first.
// Stable versions sort newer than prereleases of the same numeric core (e.g. v0.7.7 > v0.7.7-pre11),
// and numeric runs inside prerelease suffixes compare numerically (e.g. pre11 > pre9).
func CompareVersionsDesc(a, b string) int {
	coreA, preA := splitVersionCoreAndPre(a)
	coreB, preB := splitVersionCoreAndPre(b)

	pa := splitNumericPrefix(coreA)
	pb := splitNumericPrefix(coreB)
	n := max(len(pa), len(pb))
	for i := range n {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va != vb {
			return cmp.Compare(vb, va)
		}
	}

	// Stable (no prerelease) sorts newer than prerelease.
	if (preA == "") != (preB == "") {
		if preA == "" {
			return -1
		}
		return 1
	}
	if preA != "" && preB != "" {
		if c := compareNaturalDesc(preA, preB); c != 0 {
			return c
		}
	}

	return cmp.Compare(b, a)
}

func isPrereleaseVersion(v string) bool {
	_, pre := splitVersionCoreAndPre(v)
	return pre != ""
}

func splitVersionCoreAndPre(v string) (core, pre string) {
	s := strings.TrimSpace(v)
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	// Strip build metadata (+...)
	s, _, _ = strings.Cut(s, "+")
	core, pre, _ = strings.Cut(s, "-")
	return core, pre
}

func compareNaturalDesc(a, b string) int {
	la := strings.ToLower(a)
	lb := strings.ToLower(b)
	ia, ib := 0, 0
	for ia < len(la) && ib < len(lb) {
		da := la[ia] >= '0' && la[ia] <= '9'
		db := lb[ib] >= '0' && lb[ib] <= '9'
		if da && db {
			ea := ia
			for ea < len(la) && la[ea] >= '0' && la[ea] <= '9' {
				ea++
			}
			eb := ib
			for eb < len(lb) && lb[eb] >= '0' && lb[eb] <= '9' {
				eb++
			}
			na, errA := strconv.Atoi(la[ia:ea])
			nb, errB := strconv.Atoi(lb[ib:eb])
			if errA == nil && errB == nil {
				if na != nb {
					return cmp.Compare(nb, na)
				}
			} else if c := cmp.Compare(lb[ib:eb], la[ia:ea]); c != 0 {
				return c
			}
			ia, ib = ea, eb
			continue
		}
		if la[ia] != lb[ib] {
			return cmp.Compare(lb[ib], la[ia])
		}
		ia++
		ib++
	}
	return cmp.Compare(len(lb), len(la))
}

func splitNumericPrefix(v string) []int {
	var nums []int
	for p := range strings.SplitSeq(v, ".") {
		end := 0
		for end < len(p) && p[end] >= '0' && p[end] <= '9' {
			end++
		}
		if end == 0 {
			break
		}
		n, err := strconv.Atoi(p[:end])
		if err != nil {
			break
		}
		nums = append(nums, n)
		if end < len(p) {
			break
		}
	}
	return nums
}
