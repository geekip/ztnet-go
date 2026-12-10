// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/geekip/ztnet-go/internal/store"
	"github.com/geekip/ztnet-go/internal/zerotier"
)

type route struct {
	Target string  `json:"target"`
	Via    *string `json:"via"`
}

type pool struct {
	Start string `json:"ipRangeStart"`
	End   string `json:"ipRangeEnd"`
}

type assignMode struct {
	ZT bool `json:"zt"`
}

type networkInput struct {
	Name                 *string     `json:"name,omitempty"`
	Private              *bool       `json:"private,omitempty"`
	MTU                  *int        `json:"mtu,omitempty"`
	MulticastLimit       *int        `json:"multicastLimit,omitempty"`
	EnableBroadcast      *bool       `json:"enableBroadcast,omitempty"`
	AllowPassiveBridging *bool       `json:"allowPassiveBridging,omitempty"`
	Routes               *[]route    `json:"routes,omitempty"`
	Pools                *[]pool     `json:"ipAssignmentPools,omitempty"`
	V4AssignMode         *assignMode `json:"v4AssignMode,omitempty"`
}

func (input *networkInput) validate(create bool) error {
	if create && input.Name == nil {
		return errors.New("Network name is required")
	}
	if input.Name != nil {
		*input.Name = strings.TrimSpace(*input.Name)
		if *input.Name == "" || utf8.RuneCountInString(*input.Name) > 128 {
			return errors.New("Network name must contain 1–128 characters")
		}
	}
	if input.MTU != nil && (*input.MTU < 576 || *input.MTU > 10000) {
		return errors.New("MTU must be between 576 and 10000")
	}
	if input.MulticastLimit != nil && (*input.MulticastLimit < 0 || *input.MulticastLimit > 65535) {
		return errors.New("Multicast limit must be between 0 and 65535")
	}
	if input.Routes != nil {
		if len(*input.Routes) > 128 {
			return errors.New("A maximum of 128 managed routes is supported")
		}
		seen := make(map[string]bool)
		for index := range *input.Routes {
			item := &(*input.Routes)[index]
			prefix, err := netip.ParsePrefix(item.Target)
			if err != nil {
				return fmt.Errorf("Route %d has an invalid CIDR", index+1)
			}
			item.Target = prefix.Masked().String()
			viaKey := ""
			if item.Via != nil {
				if strings.TrimSpace(*item.Via) == "" {
					item.Via = nil
				} else {
					via, err := netip.ParseAddr(*item.Via)
					if err != nil || via.Zone() != "" || via.Is4() != prefix.Addr().Is4() {
						return fmt.Errorf("Route %d gateway must use the same IP family as its target", index+1)
					}
					*item.Via = via.String()
					viaKey = *item.Via
				}
			}
			key := item.Target + "|" + viaKey
			if seen[key] {
				return fmt.Errorf("Route %d duplicates another route", index+1)
			}
			seen[key] = true
		}
	}
	if input.Pools != nil {
		if len(*input.Pools) > 32 {
			return errors.New("A maximum of 32 address pools is supported")
		}
		for index := range *input.Pools {
			item := &(*input.Pools)[index]
			start, firstErr := netip.ParseAddr(item.Start)
			end, lastErr := netip.ParseAddr(item.End)
			if firstErr != nil || lastErr != nil || !start.Is4() || !end.Is4() || start.Compare(end) > 0 {
				return fmt.Errorf("Address pool %d must be an ordered IPv4 range", index+1)
			}
			item.Start, item.End = start.String(), end.String()
		}
	}
	return nil
}

func object(value any) zerotier.Object {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err) // Only fixed JSON-safe input structs call this helper.
	}
	result := zerotier.Object{}
	if err := json.Unmarshal(encoded, &result); err != nil {
		panic(err)
	}
	return result
}

func (s *Server) networks(w http.ResponseWriter, r *http.Request, _ store.Session) {
	networks, err := s.controller.Networks(r.Context())
	if err != nil {
		upstreamError(w, err)
		return
	}
	if networks == nil {
		networks = []zerotier.Object{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"networks": networks})
}

func (s *Server) network(w http.ResponseWriter, r *http.Request, _ store.Session) {
	network, err := s.controller.Network(r.Context(), r.PathValue("nwid"))
	if err != nil {
		upstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"network": network})
}

func (s *Server) createNetwork(w http.ResponseWriter, r *http.Request, session store.Session) {
	var input networkInput
	if !decodeJSON(w, r, &input) {
		return
	}
	if err := input.validate(true); err != nil {
		invalidInput(w, err)
		return
	}
	network, err := s.controller.CreateNetwork(r.Context(), object(input))
	if err != nil {
		upstreamError(w, err)
		return
	}
	s.record(r.Context(), session.User.Username, "network.create", fmt.Sprint(network["id"]))
	writeJSON(w, http.StatusCreated, map[string]any{"network": network})
}

func (s *Server) updateNetwork(w http.ResponseWriter, r *http.Request, session store.Session) {
	var input networkInput
	if !decodeJSON(w, r, &input) {
		return
	}
	if err := input.validate(false); err != nil {
		invalidInput(w, err)
		return
	}
	patch := object(input)
	if len(patch) == 0 {
		invalidInput(w, errors.New("At least one network setting is required"))
		return
	}
	nwid := r.PathValue("nwid")
	network, err := s.controller.UpdateNetwork(r.Context(), nwid, patch)
	if err != nil {
		upstreamError(w, err)
		return
	}
	s.record(r.Context(), session.User.Username, "network.update", nwid)
	writeJSON(w, http.StatusOK, map[string]any{"network": network})
}

func (s *Server) deleteNetwork(w http.ResponseWriter, r *http.Request, session store.Session) {
	nwid := r.PathValue("nwid")
	if err := s.controller.DeleteNetwork(r.Context(), nwid); err != nil {
		upstreamError(w, err)
		return
	}
	if err := s.db.DeleteNetworkMetadata(r.Context(), nwid); err != nil {
		// The upstream operation has succeeded. Report that truth, and log cleanup failure.
		s.record(r.Context(), session.User.Username, "network.delete.metadata_cleanup_failed", nwid)
	} else {
		s.record(r.Context(), session.User.Username, "network.delete", nwid)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type memberInput struct {
	Authorized      *bool     `json:"authorized,omitempty"`
	IPAssignments   *[]string `json:"ipAssignments,omitempty"`
	NoAutoAssignIPs *bool     `json:"noAutoAssignIps,omitempty"`
	ActiveBridge    *bool     `json:"activeBridge,omitempty"`
	Name            *string   `json:"name,omitempty"`
	Note            *string   `json:"note,omitempty"`
}

func (input *memberInput) validate() error {
	if input.Name != nil && utf8.RuneCountInString(*input.Name) > 128 {
		return errors.New("Member name must not exceed 128 characters")
	}
	if input.Note != nil && len(*input.Note) > 4096 {
		return errors.New("Member note must not exceed 4096 bytes")
	}
	if input.IPAssignments != nil {
		if len(*input.IPAssignments) > 32 {
			return errors.New("A maximum of 32 addresses is supported")
		}
		seen := make(map[string]bool)
		for index, value := range *input.IPAssignments {
			ip, err := netip.ParseAddr(value)
			if err != nil || ip.Zone() != "" {
				return fmt.Errorf("Address %d is not a valid IPv4 or IPv6 address", index+1)
			}
			canonical := ip.String()
			if seen[canonical] {
				return errors.New("Duplicate member IP address")
			}
			seen[canonical] = true
			(*input.IPAssignments)[index] = canonical
		}
	}
	return nil
}

func decorateMember(member zerotier.Object, nwid, nodeid string, meta store.MemberMeta) zerotier.Object {
	member["id"] = nodeid
	member["nwid"] = nwid
	member["name"] = meta.Name
	member["note"] = meta.Note
	if member["ipAssignments"] == nil {
		member["ipAssignments"] = []string{}
	}
	return member
}

func (s *Server) members(w http.ResponseWriter, r *http.Request, _ store.Session) {
	nwid := r.PathValue("nwid")
	members, err := s.controller.Members(r.Context(), nwid)
	if err != nil {
		upstreamError(w, err)
		return
	}
	metadata, err := s.db.MemberMetadata(r.Context(), nwid)
	if err != nil {
		internalError(w, err)
		return
	}
	if members == nil {
		members = []zerotier.Object{}
	}
	for _, member := range members {
		id, _ := member["id"].(string)
		decorateMember(member, nwid, id, metadata[id])
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": members})
}

func (s *Server) updateMember(w http.ResponseWriter, r *http.Request, session store.Session) {
	var input memberInput
	if !decodeJSON(w, r, &input) {
		return
	}
	if err := input.validate(); err != nil {
		invalidInput(w, err)
		return
	}
	patch := object(input)
	if len(patch) == 0 {
		invalidInput(w, errors.New("At least one member setting is required"))
		return
	}
	delete(patch, "name")
	delete(patch, "note")
	nwid, nodeid := r.PathValue("nwid"), r.PathValue("nodeid")
	metadata, err := s.db.MemberMetadata(r.Context(), nwid)
	if err != nil {
		internalError(w, err)
		return
	}
	meta := metadata[nodeid]
	if input.Name != nil {
		meta.Name = strings.TrimSpace(*input.Name)
	}
	if input.Note != nil {
		meta.Note = *input.Note
	}
	var member zerotier.Object
	if len(patch) == 0 {
		member, err = s.controller.Member(r.Context(), nwid, nodeid)
	} else {
		member, err = s.controller.UpdateMember(r.Context(), nwid, nodeid, patch)
	}
	if err != nil {
		upstreamError(w, err)
		return
	}
	if input.Name != nil || input.Note != nil {
		if err := s.db.SetMemberMetadata(r.Context(), nwid, nodeid, meta.Name, meta.Note); err != nil {
			s.record(r.Context(), session.User.Username, "member.update.metadata_failed", nwid+"/"+nodeid)
			writeError(w, http.StatusInternalServerError, "metadata_save_failed", "Controller settings were applied, but the member name or note could not be saved; refresh before retrying")
			return
		}
	}
	s.record(r.Context(), session.User.Username, "member.update", nwid+"/"+nodeid)
	writeJSON(w, http.StatusOK, map[string]any{"member": decorateMember(member, nwid, nodeid, meta)})
}

func (s *Server) deleteMember(w http.ResponseWriter, r *http.Request, session store.Session) {
	nwid, nodeid := r.PathValue("nwid"), r.PathValue("nodeid")
	if err := s.controller.DeleteMember(r.Context(), nwid, nodeid); err != nil {
		upstreamError(w, err)
		return
	}
	if err := s.db.DeleteMemberMetadata(r.Context(), nwid, nodeid); err != nil {
		s.record(r.Context(), session.User.Username, "member.delete.metadata_cleanup_failed", nwid+"/"+nodeid)
	} else {
		s.record(r.Context(), session.User.Username, "member.delete", nwid+"/"+nodeid)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
