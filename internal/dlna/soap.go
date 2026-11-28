package dlna

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

func soapArg(body, name string) string {
	re := regexp.MustCompile(`<(?:[a-zA-Z0-9]+:)?` + name + `(?:\s[^>]*)?>([\s\S]*?)</(?:[a-zA-Z0-9]+:)?` + name + `>`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return html.UnescapeString(strings.TrimSpace(m[1]))
}

type kv struct {
	k string
	v any
}

func (s *Server) soap(w http.ResponseWriter, service, action, body, base string) {
	var out []kv
	switch service + "#" + action {
	case "ContentDirectory#Browse":
		tree := s.tree()
		id := soapArg(body, "ObjectID")
		if id == "" {
			id = "0"
		}
		n := tree[id]
		if n == nil {
			fault(w, 701, "No such object")
			return
		}
		start, _ := strconv.Atoi(soapArg(body, "StartingIndex"))
		count, _ := strconv.Atoi(soapArg(body, "RequestedCount"))
		if soapArg(body, "BrowseFlag") == "BrowseMetadata" {
			out = append(out, kv{"Result", s.didl([]*node{n}, base)}, kv{"NumberReturned", 1}, kv{"TotalMatches", 1})
		} else {
			kids := n.children
			if start < 0 || start > len(kids) {
				start = len(kids)
			}
			end := len(kids)
			if count > 0 && start+count < end {
				end = start + count
			}
			page := kids[start:end]
			out = append(out, kv{"Result", s.didl(page, base)}, kv{"NumberReturned", len(page)}, kv{"TotalMatches", len(kids)})
		}
		out = append(out, kv{"UpdateID", s.updateID.Load()})
	case "ContentDirectory#GetSystemUpdateID":
		out = append(out, kv{"Id", s.updateID.Load()})
	case "ContentDirectory#GetSearchCapabilities":
		out = append(out, kv{"SearchCaps", ""})
	case "ContentDirectory#GetSortCapabilities":
		out = append(out, kv{"SortCaps", ""})
	case "ContentDirectory#X_GetFeatureList":
		out = append(out, kv{"FeatureList", `<?xml version="1.0" encoding="UTF-8"?><Features xmlns="urn:schemas-upnp-org:av:avs" ` +
			`xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><Feature name="samsung.com_BASICVIEW" version="1">` +
			`<container id="0" type="object.item.videoItem"/><container id="0" type="object.item.audioItem"/></Feature></Features>`})
	case "ContentDirectory#X_SetBookmark":
	case "ConnectionManager#GetProtocolInfo":
		var src []string
		for _, m := range media.AllMimes() {
			src = append(src, "http-get:*:"+m+":*")
		}
		out = append(out, kv{"Source", strings.Join(src, ",")}, kv{"Sink", ""})
	case "ConnectionManager#GetCurrentConnectionIDs":
		out = append(out, kv{"ConnectionIDs", "0"})
	case "ConnectionManager#GetCurrentConnectionInfo":
		out = append(out, kv{"RcsID", -1}, kv{"AVTransportID", -1}, kv{"ProtocolInfo", ""}, kv{"PeerConnectionManager", ""},
			kv{"PeerConnectionID", -1}, kv{"Direction", "Output"}, kv{"Status", "OK"})
	default:
		fault(w, 401, "Invalid Action")
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" `+
		`s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%sResponse xmlns:u="urn:schemas-upnp-org:service:%s:1">`, action, service)
	for _, p := range out {
		fmt.Fprintf(&b, "<%s>%s</%s>", p.k, x(p.v), p.k)
	}
	fmt.Fprintf(&b, "</u:%sResponse></s:Body></s:Envelope>", action)
	w.Header().Set("EXT", "")
	writeXML(w, b.String())
}

func fault(w http.ResponseWriter, code int, desc string) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.WriteHeader(500)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" `+
		`s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><s:Fault><faultcode>s:Client</faultcode>`+
		`<faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode>`+
		`<errorDescription>%s</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`, code, desc)
}

func (s *Server) deviceXML(base string) string {
	icon := ""
	if s.Icon != nil {
		icon = `<iconList><icon><mimetype>image/png</mimetype><width>120</width><height>120</height><depth>24</depth><url>/icon.png</url></icon></iconList>`
	}
	serial := s.UUID
	if len(serial) > 8 {
		serial = serial[:8]
	}
	return `<?xml version="1.0" encoding="utf-8"?>` +
		`<root xmlns="urn:schemas-upnp-org:device-1-0" xmlns:dlna="urn:schemas-dlna-org:device-1-0" xmlns:sec="http://www.sec.co.kr/dlna">` +
		`<specVersion><major>1</major><minor>0</minor></specVersion><URLBase>` + base + `/</URLBase><device>` +
		`<deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>` +
		`<dlna:X_DLNADOC>DMS-1.50</dlna:X_DLNADOC><sec:ProductCap>smi,DCM10,getMediaInfo.sec,getCaptionInfo.sec</sec:ProductCap>` +
		`<friendlyName>` + x(s.Name) + `</friendlyName><manufacturer>Delos</manufacturer><manufacturerURL>https://github.com/un4ckn0wl3z/delos-dlna</manufacturerURL>` +
		`<modelDescription>delos-dlna media server</modelDescription><modelName>delos-dlna</modelName><modelNumber>1</modelNumber>` +
		`<serialNumber>` + x(serial) + `</serialNumber><UDN>uuid:` + x(s.UUID) + `</UDN>` + icon +
		`<serviceList>` +
		`<service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType><serviceId>urn:upnp-org:serviceId:ContentDirectory</serviceId>` +
		`<SCPDURL>/cd.xml</SCPDURL><controlURL>/ctl/cd</controlURL><eventSubURL>/evt/cd</eventSubURL></service>` +
		`<service><serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType><serviceId>urn:upnp-org:serviceId:ConnectionManager</serviceId>` +
		`<SCPDURL>/cm.xml</SCPDURL><controlURL>/ctl/cm</controlURL><eventSubURL>/evt/cm</eventSubURL></service>` +
		`</serviceList><presentationURL>` + base + `/</presentationURL></device></root>`
}

type arg struct{ name, dir, rel string }

func scpd(actions, vars string) string {
	return `<?xml version="1.0" encoding="utf-8"?><scpd xmlns="urn:schemas-upnp-org:service-1-0">` +
		`<specVersion><major>1</major><minor>0</minor></specVersion><actionList>` + actions + `</actionList><serviceStateTable>` + vars + `</serviceStateTable></scpd>`
}

func act(name string, args ...arg) string {
	var b strings.Builder
	b.WriteString("<action><name>" + name + "</name><argumentList>")
	for _, a := range args {
		b.WriteString("<argument><name>" + a.name + "</name><direction>" + a.dir + "</direction><relatedStateVariable>" + a.rel + "</relatedStateVariable></argument>")
	}
	b.WriteString("</argumentList></action>")
	return b.String()
}

func sv(name, typ string, events bool, allowed ...string) string {
	ev := "no"
	if events {
		ev = "yes"
	}
	al := ""
	if len(allowed) > 0 {
		al = "<allowedValueList>"
		for _, v := range allowed {
			al += "<allowedValue>" + v + "</allowedValue>"
		}
		al += "</allowedValueList>"
	}
	return `<stateVariable sendEvents="` + ev + `"><name>` + name + "</name><dataType>" + typ + "</dataType>" + al + "</stateVariable>"
}

var cdSCPD = scpd(
	act("Browse", arg{"ObjectID", "in", "A_ARG_TYPE_ObjectID"}, arg{"BrowseFlag", "in", "A_ARG_TYPE_BrowseFlag"}, arg{"Filter", "in", "A_ARG_TYPE_Filter"},
		arg{"StartingIndex", "in", "A_ARG_TYPE_Index"}, arg{"RequestedCount", "in", "A_ARG_TYPE_Count"}, arg{"SortCriteria", "in", "A_ARG_TYPE_SortCriteria"},
		arg{"Result", "out", "A_ARG_TYPE_Result"}, arg{"NumberReturned", "out", "A_ARG_TYPE_Count"}, arg{"TotalMatches", "out", "A_ARG_TYPE_Count"},
		arg{"UpdateID", "out", "A_ARG_TYPE_UpdateID"})+
		act("GetSearchCapabilities", arg{"SearchCaps", "out", "SearchCapabilities"})+
		act("GetSortCapabilities", arg{"SortCaps", "out", "SortCapabilities"})+
		act("GetSystemUpdateID", arg{"Id", "out", "SystemUpdateID"}),
	sv("A_ARG_TYPE_ObjectID", "string", false)+sv("A_ARG_TYPE_BrowseFlag", "string", false, "BrowseMetadata", "BrowseDirectChildren")+
		sv("A_ARG_TYPE_Filter", "string", false)+sv("A_ARG_TYPE_Index", "ui4", false)+sv("A_ARG_TYPE_Count", "ui4", false)+
		sv("A_ARG_TYPE_SortCriteria", "string", false)+sv("A_ARG_TYPE_Result", "string", false)+sv("A_ARG_TYPE_UpdateID", "ui4", false)+
		sv("SearchCapabilities", "string", false)+sv("SortCapabilities", "string", false)+sv("SystemUpdateID", "ui4", true),
)

var cmSCPD = scpd(
	act("GetProtocolInfo", arg{"Source", "out", "SourceProtocolInfo"}, arg{"Sink", "out", "SinkProtocolInfo"})+
		act("GetCurrentConnectionIDs", arg{"ConnectionIDs", "out", "CurrentConnectionIDs"})+
		act("GetCurrentConnectionInfo", arg{"ConnectionID", "in", "A_ARG_TYPE_ConnectionID"}, arg{"RcsID", "out", "A_ARG_TYPE_RcsID"},
			arg{"AVTransportID", "out", "A_ARG_TYPE_AVTransportID"}, arg{"ProtocolInfo", "out", "A_ARG_TYPE_ProtocolInfo"},
			arg{"PeerConnectionManager", "out", "A_ARG_TYPE_ConnectionManager"}, arg{"PeerConnectionID", "out", "A_ARG_TYPE_ConnectionID"},
			arg{"Direction", "out", "A_ARG_TYPE_Direction"}, arg{"Status", "out", "A_ARG_TYPE_ConnectionStatus"}),
	sv("SourceProtocolInfo", "string", true)+sv("SinkProtocolInfo", "string", true)+sv("CurrentConnectionIDs", "string", true)+
		sv("A_ARG_TYPE_ConnectionID", "i4", false)+sv("A_ARG_TYPE_RcsID", "i4", false)+sv("A_ARG_TYPE_AVTransportID", "i4", false)+
		sv("A_ARG_TYPE_ProtocolInfo", "string", false)+sv("A_ARG_TYPE_ConnectionManager", "string", false)+
		sv("A_ARG_TYPE_Direction", "string", false, "Input", "Output")+
		sv("A_ARG_TYPE_ConnectionStatus", "string", false, "OK", "ContentFormatMismatch", "InsufficientBandwidth", "UnreliableChannel", "Unknown"),
)
