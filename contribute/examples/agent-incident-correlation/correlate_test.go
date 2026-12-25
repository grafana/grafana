package correlate

import (
	"reflect"
	"testing"
	"time"
)

func TestCorrelateFixedWindow(t *testing.T){
	base:=time.Unix(100,0)
	alerts:=[]Alert{{"c","api",base.Add(10*time.Minute)},{"b","api",base.Add(9*time.Minute)},{"a","api",base},{"d","db",base}}
	out,err:=Correlate(alerts,10*time.Minute)
	if err!=nil||len(out)!=3{t.Fatalf("unexpected groups: %+v %v",out,err)}
	if !reflect.DeepEqual(out[0].Fingerprints,[]string{"a","b"})||!reflect.DeepEqual(out[1].Fingerprints,[]string{"c"})||out[2].Service!="db"{t.Fatalf("bad grouping %+v",out)}
	if alerts[0].Fingerprint!="c"{t.Fatal("mutated input")}
	reversed:=[]Alert{alerts[3],alerts[2],alerts[1],alerts[0]}
	again,err:=Correlate(reversed,10*time.Minute)
	if err!=nil||!reflect.DeepEqual(out,again){t.Fatal("arrival order changed output")}
}
func TestCorrelateRejectInvalid(t *testing.T){
	a:=Alert{"x","api",time.Now()}
	for _,input:=range [][]Alert{{a,a},{{"","api",a.At}},{{"x","",a.At}},{{"x","api",time.Time{}}}}{
		if _,err:=Correlate(input,time.Minute);err==nil{t.Fatal("accepted invalid evidence")}
	}
	if _,err:=Correlate(nil,0);err==nil{t.Fatal("accepted zero window")}
}
