package holdouts

import (
	"strings"
	"testing"
)

const sample = `,Project,Maintainer Name,Company,Github Name,OWNERS/MAINTAINERS
Graduated,Kubernetes steering,Janet Kuo,Google,janetkuo,https://git.k8s.io/steering#members
,,Kat Cosgrove,VillageSQL,katcosgrove,
,Kubernetes maintainers,Tim Pepper,VMware,tpepper,
Graduated,Prometheus,Alex Greenbank,Grafana,alexgreenbank,https://prometheus.io/governance/#team-members
Graduated,Linkerd,Oliver Gould,Buoyant,olix0r,https://github.com/linkerd/linkerd2/blob/main/MAINTAINERS.md
,Steering Committee,Andrew Campbell,Microsoft,campbel,
Graduated,TiKV,Sid Dong,PingCAP,siddontang,
`

func TestParseTreatsBlankMaturityRowsAsTeamsOfTheProjectAbove(t *testing.T) {
	got, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Kubernetes steering", "Prometheus", "Linkerd", "TiKV"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseRejectsOtherShapes(t *testing.T) {
	for name, body := range map[string]string{
		"empty":        "",
		"wrong header": "a,b,c\nx,y,z\n",
		"no projects":  ",Project,Maintainer\n,,someone\n",
	} {
		if _, err := Parse(strings.NewReader(body)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestMatches(t *testing.T) {
	labels := []string{"Kubernetes steering", "Prometheus", "Linkerd", "TiKV", "Knative"}
	for name, want := range map[string]bool{
		"Kubernetes":     true,
		"kubernetes":     true,
		"  Prometheus  ": true,
		"TiKV":           true,
		"Kube":           false,
		"Linker":         false,
		"Argo":           false,
		"":               false,
	} {
		if got := Matches(labels, name); got != want {
			t.Errorf("Matches(%q) = %v, want %v", name, got, want)
		}
	}
}
