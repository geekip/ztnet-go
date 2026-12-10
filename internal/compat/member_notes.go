// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"sort"
	"strings"
)

func (a *App) notedMemberIDs(ctx context.Context, actor *Actor, input Object) (any, error) {
	if _, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "READ_ONLY"); err != nil {
		return nil, err
	}
	if _, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "USER"); err != nil {
		return Object{"memberIds": []string{}, "canView": false}, nil
	}
	docs, err := a.Docs(ctx, "member-note")
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, doc := range docs {
		if Str(doc["nwid"]) == Str(input["nwid"]) && strings.TrimSpace(Str(doc["notes"])) != "" {
			ids = append(ids, Str(doc["memberId"]))
		}
	}
	sort.Strings(ids)
	return Object{"memberIds": ids, "canView": true}, nil
}

func (a *App) getMemberNotes(ctx context.Context, actor *Actor, input Object) (any, error) {
	if _, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "USER"); err != nil {
		return nil, err
	}
	nodeid := Str(input["memberId"])
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	note, err := a.Doc(ctx, "member-note", Str(input["nwid"])+":"+nodeid)
	if err != nil {
		return nil, err
	}
	return Object{"notes": Str(note["notes"]), "updatedAt": note["updatedAt"], "canEdit": true}, nil
}

func (a *App) updateMemberNotes(ctx context.Context, actor *Actor, input Object) (any, error) {
	network, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "USER")
	if err != nil {
		return nil, err
	}
	nwid, nodeid := Str(input["nwid"]), Str(input["memberId"])
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	notes, ok := input["notes"].(string)
	if !ok || len([]rune(notes)) > 10000 {
		return nil, Fail(400, "BAD_REQUEST", "Member notes must contain at most 10000 characters")
	}
	notes = strings.TrimSpace(notes)
	metadata, err := a.Doc(ctx, "member", nwid+":"+nodeid)
	if err != nil {
		return nil, err
	}
	if len(metadata) == 0 {
		if _, err := a.Controller.Member(ctx, nwid, nodeid); err != nil {
			return nil, err
		}
		if _, err := a.ensureMemberMetadata(ctx, nwid, nodeid); err != nil {
			return nil, err
		}
	}
	if notes == "" {
		err = a.DeleteDoc(ctx, "member-note", nwid+":"+nodeid)
	} else {
		err = a.SaveDoc(ctx, "member-note", nwid+":"+nodeid, Object{"nwid": nwid, "memberId": nodeid, "notes": notes, "updatedAt": Now(), "updatedById": Str(actor.ID)})
	}
	if err != nil {
		return nil, err
	}
	// Notes are intentionally excluded from audit and webhook payloads.
	a.Record(ctx, actor, "member.notes", nwid+"/"+nodeid, Str(network["organizationId"]))
	return Object{"hasNotes": notes != ""}, nil
}

func (a *App) memberByNumericID(ctx context.Context, nwid string, nodeid float64) (Object, error) {
	docs, err := a.Docs(ctx, "member")
	if err != nil {
		return nil, err
	}
	for _, doc := range docs {
		if Str(doc["nwid"]) == nwid && Num(doc["nodeid"]) == nodeid {
			return doc, nil
		}
	}
	return nil, Fail(404, "NOT_FOUND", "Member does not belong to this network")
}

func (a *App) memberAnnotationRows(ctx context.Context, nwid string, nodeid float64) ([]Object, error) {
	docs, err := a.Docs(ctx, "annotation-link")
	if err != nil {
		return nil, err
	}
	out := []Object{}
	for _, doc := range docs {
		if Str(doc["nwid"]) != nwid || Num(doc["nodeid"]) != nodeid {
			continue
		}
		label, err := a.Doc(ctx, "annotation", Str(doc["notationId"]))
		if err != nil {
			return nil, err
		}
		if len(label) == 0 || Str(label["nwid"]) != nwid {
			continue
		}
		label["id"] = label["notationId"]
		out = append(out, Merge(doc, Object{"label": label}))
	}
	return out, nil
}

func (a *App) addAnnotation(ctx context.Context, actor *Actor, input Object) (any, error) {
	network, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "USER")
	if err != nil {
		return nil, err
	}
	nwid := Str(input["nwid"])
	if _, err := a.memberByNumericID(ctx, nwid, Num(input["nodeid"])); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(Str(input["name"]))
	if name == "" || len(name) > 256 {
		return nil, Fail(400, "BAD_REQUEST", "Annotation name must contain 1–256 bytes")
	}
	docs, err := a.Docs(ctx, "annotation")
	if err != nil {
		return nil, err
	}
	var label Object
	for _, doc := range docs {
		if Str(doc["nwid"]) == nwid && Str(doc["name"]) == name {
			label = doc
			break
		}
	}
	if label == nil {
		color := Str(input["color"])
		if color == "" {
			color = "rgb(34,197,94)"
		}
		if len(color) > 100 || len(Str(input["description"])) > 4096 {
			return nil, Fail(400, "BAD_REQUEST", "Annotation text exceeds length limit")
		}
		id := networkNumber(ID())
		label = Object{"notationId": id, "nwid": nwid, "name": name, "color": color, "description": Str(input["description"])}
		if err := a.SaveDoc(ctx, "annotation", Str(id), label); err != nil {
			return nil, err
		}
	}
	link := Object{"nwid": nwid, "notationId": label["notationId"], "nodeid": input["nodeid"]}
	if err := a.SaveDoc(ctx, "annotation-link", Str(label["notationId"])+":"+Str(input["nodeid"]), link); err != nil {
		return nil, err
	}
	a.Record(ctx, actor, "member.annotation", nwid, Str(network["organizationId"]))
	return link, nil
}

func (a *App) listAnnotations(ctx context.Context, actor *Actor, input Object) (any, error) {
	if _, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "READ_ONLY"); err != nil {
		return nil, err
	}
	docs, err := a.Docs(ctx, "annotation")
	if err != nil {
		return nil, err
	}
	out := []Object{}
	for _, doc := range docs {
		if Str(doc["nwid"]) == Str(input["nwid"]) {
			doc["id"] = doc["notationId"]
			out = append(out, doc)
		}
	}
	return out, nil
}

func (a *App) memberAnnotations(ctx context.Context, actor *Actor, input Object) (any, error) {
	if _, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "READ_ONLY"); err != nil {
		return nil, err
	}
	if _, err := a.memberByNumericID(ctx, Str(input["nwid"]), Num(input["nodeid"])); err != nil {
		return nil, err
	}
	return a.memberAnnotationRows(ctx, Str(input["nwid"]), Num(input["nodeid"]))
}

func (a *App) removeMemberAnnotation(ctx context.Context, actor *Actor, input Object) (any, error) {
	label, err := a.Doc(ctx, "annotation", Str(input["notationId"]))
	if err != nil {
		return nil, err
	}
	if len(label) == 0 {
		return nil, Fail(404, "NOT_FOUND", "Annotation not found")
	}
	nwid := Str(label["nwid"])
	network, err := a.RequireNetwork(ctx, actor, nwid, "USER")
	if err != nil {
		return nil, err
	}
	if _, err := a.memberByNumericID(ctx, nwid, Num(input["nodeid"])); err != nil {
		return nil, err
	}
	key := Str(input["notationId"]) + ":" + Str(input["nodeid"])
	link, err := a.Doc(ctx, "annotation-link", key)
	if err != nil {
		return nil, err
	}
	if len(link) == 0 || Str(link["nwid"]) != nwid {
		return nil, Fail(404, "NOT_FOUND", "Member annotation not found")
	}
	if err := a.DeleteDoc(ctx, "annotation-link", key); err != nil {
		return nil, err
	}
	docs, err := a.Docs(ctx, "annotation-link")
	if err != nil {
		return nil, err
	}
	used := false
	for _, doc := range docs {
		if Str(doc["notationId"]) == Str(input["notationId"]) {
			used = true
			break
		}
	}
	if !used {
		if err := a.DeleteDoc(ctx, "annotation", Str(input["notationId"])); err != nil {
			return nil, err
		}
	}
	a.Record(ctx, actor, "member.annotation.remove", nwid, Str(network["organizationId"]))
	return nil, nil
}
