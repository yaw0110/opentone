package plugin

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestFeedPluginWithSeveralSources(t *testing.T) {
	f := newMgr(t)
	text := packJSAs("feed-pack", "订阅包", "1.0.0", "", multiSrc("alpha", ""), multiSrc("beta", ""))
	res, approved, added := f.m.ReplaceFeed(context.Background(), "f1", []string{text}, nil, true)
	if len(res) != 1 || res[0].Status != FeedLoaded || res[0].ID != "feed-pack" {
		t.Fatalf("feed %+v", res)
	}
	if len(res[0].Sources) != 2 || res[0].Sources[0].ID != "alpha" || res[0].Sources[1].Hosts[0] != "beta.example" {
		t.Fatalf("sources %+v", res[0].Sources)
	}
	if len(approved["feed-pack"]) != 2 {
		t.Fatalf("approved %v", approved)
	}
	if len(added) != 2 || added[0] != "alpha" || added[1] != "beta" {
		t.Fatalf("added %v", added)
	}
	for _, id := range []string{"alpha", "beta"} {
		p, ok := f.reg.Get(id)
		if !ok || p.(*Provider).PluginID() != "feed-pack" {
			t.Fatalf("%s not loaded from the feed", id)
		}
		if err := f.db.PluginKVSet("plugin:"+id+":k", "v", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if ids := f.m.FeedIDs("f1"); len(ids) != 1 || ids[0] != "feed-pack" {
		t.Fatalf("feed ids %v", ids)
	}
	f.m.RemoveFeed("f1")
	for _, id := range []string{"alpha", "beta"} {
		if _, ok := f.reg.Get(id); ok {
			t.Fatalf("%s still registered after unsubscribing", id)
		}
		if _, ok, _ := f.db.PluginKVGet("plugin:" + id + ":k"); ok {
			t.Fatalf("%s's store not cleared", id)
		}
	}
}

func TestFeedUpdateWithANewSourceNeedsApproval(t *testing.T) {
	f := newMgr(t)
	v1 := packJSAs("feed-pack", "订阅包", "1.0.0", "", multiSrc("alpha", ""))
	_, approved, _ := f.m.ReplaceFeed(context.Background(), "f1", []string{v1}, nil, true)
	v2 := packJSAs("feed-pack", "订阅包", "2.0.0", "", multiSrc("alpha", ""), multiSrc("gamma", ""))
	res, _, _ := f.m.ReplaceFeed(context.Background(), "f1", []string{v2}, approved, false)
	if len(res) != 1 || res[0].Status != FeedNeedsApproval || !strings.Contains(res[0].Message, "gamma.example") {
		t.Fatalf("notice %+v", res)
	}
	if _, ok := f.reg.Get("gamma"); ok {
		t.Fatal("an unapproved source was loaded")
	}
}

func TestFeedDoesNotTakeOverAnInstalledSource(t *testing.T) {
	f := newMgr(t)
	f.install(t, packJSAs("pack", "包", "1.0.0", "", multiSrc("alpha", "")), OriginFile)
	text := packJSAs("feed-pack", "订阅包", "1.0.0", "", multiSrc("alpha", ""))
	res, _, added := f.m.ReplaceFeed(context.Background(), "f1", []string{text}, nil, true)
	if len(res) != 1 || res[0].Status != FeedConflict || !strings.Contains(res[0].Message, "已有同名音源") {
		t.Fatalf("conflict %+v", res)
	}
	if len(added) != 0 {
		t.Fatalf("added %v", added)
	}
	p, _ := f.reg.Get("alpha")
	if p.(*Provider).PluginID() != "pack" {
		t.Fatal("the feed replaced the installed source")
	}
}

func TestPreviewFeedListsSources(t *testing.T) {
	f := newMgr(t)
	text := packJSAs("feed-pack", "订阅包", "1.0.0", "", multiSrc("alpha", ""), multiSrc("beta", ""))
	pvs, failed := f.m.PreviewFeed(context.Background(), []string{text}, nil)
	if len(failed) != 0 || len(pvs) != 1 {
		t.Fatalf("preview %v %v", pvs, failed)
	}
	pv := pvs[0]
	if len(pv.Sources) != 2 || pv.Sources[0].ID != "alpha" || len(pv.Sources[0].NewHosts) != 1 || pv.Sources[0].NewHosts[0] != "alpha.example" {
		t.Fatalf("sources %+v", pv.Sources)
	}
	if len(pv.NewHosts) != 2 {
		t.Fatalf("union new hosts %v", pv.NewHosts)
	}
	if _, ok := f.reg.Get("alpha"); ok {
		t.Fatal("previewing must not load the plugin")
	}
}

func TestFeedRefreshKeepsStoreOfSourcesItStillHas(t *testing.T) {
	f := newMgr(t)
	v1 := packJSAs("feed-pack", "订阅包", "1.0.0", "", multiSrc("alpha", ""), multiSrc("beta", ""))
	if _, approved, _ := f.m.ReplaceFeed(context.Background(), "f1", []string{v1}, nil, true); len(approved["feed-pack"]) != 2 {
		t.Fatalf("approved %v", approved)
	}
	for _, id := range []string{"alpha", "beta"} {
		if err := f.db.PluginKVSet("plugin:"+id+":k", "v", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	v2 := packJSAs("feed-pack", "订阅包", "2.0.0", "", multiSrc("alpha", ""))
	res, _, _ := f.m.ReplaceFeed(context.Background(), "f1", []string{v2}, map[string][]string{"feed-pack": {"alpha.example"}}, false)
	if len(res) != 1 || res[0].Status != FeedLoaded {
		t.Fatalf("refresh %+v", res)
	}
	if _, ok, _ := f.db.PluginKVGet("plugin:alpha:k"); !ok {
		t.Fatal("a source the new version still has lost its store")
	}
	if _, ok, _ := f.db.PluginKVGet("plugin:beta:k"); ok {
		t.Fatal("a source the new version dropped kept its store")
	}
	if _, ok := f.reg.Get("beta"); ok {
		t.Fatal("a source the new version dropped is still registered")
	}
}

func TestClosingTheAppClearsFeedStoreButNotSettings(t *testing.T) {
	f := newMgr(t)
	text := packJSAs("feed-pack", "订阅包", "1.0.0", "", multiSrc("alpha", ""))
	f.m.ReplaceFeed(context.Background(), "f1", []string{text}, nil, true)
	if err := f.db.PluginKVSet("plugin:alpha:k", "v", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := f.settings.Replace("alpha", map[string]string{"cookie": "S"}); err != nil {
		t.Fatal(err)
	}
	f.m.Close()
	if _, ok, _ := f.db.PluginKVGet("plugin:alpha:k"); ok {
		t.Fatal("a subscription's store must not survive the app closing")
	}
	if v, ok := f.settings.Get("alpha", "cookie"); !ok || v != "S" {
		t.Fatal("the user's settings must survive the app closing")
	}
}
