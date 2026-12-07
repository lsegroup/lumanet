// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"strings"

	"github.com/emersion/go-ical"
)

// windowsZones maps the time zone names written by Outlook, Teams and Calendly
// to IANA names. Only used for reading: what is stored is never rewritten.
var windowsZones = map[string]string{
	"Eastern Standard Time": "America/New_York", "Central Standard Time": "America/Chicago",
	"Mountain Standard Time": "America/Denver", "Pacific Standard Time": "America/Los_Angeles",
	"US Mountain Standard Time": "America/Phoenix", "Alaskan Standard Time": "America/Anchorage",
	"Hawaiian Standard Time": "Pacific/Honolulu", "Atlantic Standard Time": "America/Halifax",
	"Newfoundland Standard Time": "America/St_Johns", "Canada Central Standard Time": "America/Regina",
	"Central America Standard Time": "America/Guatemala", "Mexico Standard Time": "America/Mexico_City",
	"SA Pacific Standard Time": "America/Bogota", "SA Western Standard Time": "America/La_Paz",
	"SA Eastern Standard Time": "America/Cayenne", "E. South America Standard Time": "America/Sao_Paulo",
	"Argentina Standard Time": "America/Argentina/Buenos_Aires", "US Eastern Standard Time": "America/Indiana/Indianapolis",
	"GMT Standard Time": "Europe/London", "Greenwich Standard Time": "Atlantic/Reykjavik",
	"W. Europe Standard Time": "Europe/Berlin", "Central Europe Standard Time": "Europe/Budapest",
	"Central European Standard Time": "Europe/Warsaw", "Romance Standard Time": "Europe/Paris",
	"GTB Standard Time": "Europe/Bucharest", "E. Europe Standard Time": "Europe/Chisinau",
	"FLE Standard Time": "Europe/Kiev", "Turkey Standard Time": "Europe/Istanbul",
	"Russian Standard Time": "Europe/Moscow", "Israel Standard Time": "Asia/Jerusalem",
	"Egypt Standard Time": "Africa/Cairo", "South Africa Standard Time": "Africa/Johannesburg",
	"W. Central Africa Standard Time": "Africa/Lagos", "E. Africa Standard Time": "Africa/Nairobi",
	"Arabian Standard Time": "Asia/Dubai", "Arab Standard Time": "Asia/Riyadh", "Iran Standard Time": "Asia/Tehran",
	"Pakistan Standard Time": "Asia/Karachi", "India Standard Time": "Asia/Kolkata",
	"Bangladesh Standard Time": "Asia/Dhaka", "SE Asia Standard Time": "Asia/Bangkok",
	"China Standard Time": "Asia/Shanghai", "Singapore Standard Time": "Asia/Singapore",
	"Taipei Standard Time": "Asia/Taipei", "Tokyo Standard Time": "Asia/Tokyo", "Korea Standard Time": "Asia/Seoul",
	"AUS Eastern Standard Time": "Australia/Sydney", "E. Australia Standard Time": "Australia/Brisbane",
	"W. Australia Standard Time": "Australia/Perth", "New Zealand Standard Time": "Pacific/Auckland",
	"UTC": "UTC", "Coordinated Universal Time": "UTC", "Greenwich Mean Time": "UTC",
}

var timeProps = []string{ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropRecurrenceID, ical.PropExceptionDates, ical.PropRecurrenceDates}

// withIANAZones returns ev unchanged, or a copy whose time properties name
// IANA zones where the original used a Windows zone name.
func withIANAZones(ev *ical.Event) *ical.Event {
	need := false
	for _, name := range timeProps {
		for _, p := range ev.Props.Values(name) {
			if _, ok := windowsZones[strings.TrimSpace(p.Params.Get(ical.ParamTimezoneID))]; ok {
				need = true
			}
		}
	}
	if !need {
		return ev
	}
	comp := ical.NewComponent(ev.Name)
	for name, props := range ev.Props {
		for i := range props {
			p := props[i] // copy
			params := ical.Params{}
			for k, v := range p.Params {
				params[k] = append([]string(nil), v...)
			}
			p.Params = params
			if z, ok := windowsZones[strings.TrimSpace(p.Params.Get(ical.ParamTimezoneID))]; ok {
				p.Params.Set(ical.ParamTimezoneID, z)
			}
			comp.Props[name] = append(comp.Props[name], p)
		}
	}
	comp.Children = ev.Children
	return &ical.Event{Component: comp}
}
