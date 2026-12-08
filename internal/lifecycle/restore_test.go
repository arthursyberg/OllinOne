package lifecycle

import (
	"reflect"
	"testing"
)

func TestMergeEnv(t *testing.T) {
	have := []string{"A=1", "PASSWORD=old", "B=2"}
	got, changed := mergeEnv(have, []string{"PASSWORD=new"})
	if want := []string{"A=1", "PASSWORD=new", "B=2"}; !changed || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v %v, want %v changed", got, changed, want)
	}
	if _, changed := mergeEnv(have, []string{"PASSWORD=old", "A=1"}); changed {
		t.Fatal("same values counted as a change")
	}
	got, changed = mergeEnv(have, []string{"C=3"})
	if want := []string{"A=1", "PASSWORD=old", "B=2", "C=3"}; !changed || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
