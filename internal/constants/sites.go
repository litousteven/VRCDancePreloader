package constants

import (
	"strings"

	"github.com/samber/lo"
)

var pypySites = []string{
	//"jd.pypy.moe",
	"api.pypy.dance",
	"cdn.pypy.dance",
}
var wannaSites = []string{
	"api.udon.dance",
	"api.wannadance.online",
}
var duduSites = []string{
	"api.dudufit.dance",
}
var allSites = []string{
	// PyPyDance
	"jd.pypy.moe",
	"api.pypy.dance",
	// WannaDance
	"api.udon.dance",
	"api.wannadance.online",
	// DuDuFitDance
	"api.dudufit.dance",
}

var httpsSites = []string{
	// PyPyDance

	// WannaDance

	// DuDuFitDance
	"api.dudufit.dance",
}

func IsPyPySite(host string) bool {
	return lo.IndexOf(pypySites, host) >= 0 ||
		strings.HasSuffix(host, ".api.pypy.dance") ||
		strings.HasSuffix(host, ".cdn.pypy.dance")
}
func IsWannaSite(host string) bool {
	return lo.IndexOf(wannaSites, host) >= 0
}
func IsDuDuSite(host string) bool {
	return lo.IndexOf(duduSites, host) >= 0
}
func IsHttpsSite(host string) bool {
	return lo.IndexOf(httpsSites, host) >= 0
}

func AllPyPySites() []string {
	return pypySites
}
func AllWannaSites() []string {
	return wannaSites
}
func AllDuDuSites() []string {
	return duduSites
}

func CopyAllSites() []string {
	ret := make([]string, len(allSites))
	copy(ret, allSites)
	return ret
}
