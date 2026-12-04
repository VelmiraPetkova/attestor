# Example guarantee: the data behind every semantic model must be fresh.
#
# Freshness facts are pushed into OPA as bundle data, e.g.
#   data.attestor.freshness["sales-v3"] = {"age_seconds": 120}
# The allowed age can be overridden per contract with spec.parameters.maxAgeSeconds.
package attestor.data_freshness

default max_age := 3600

max_age := input.parameters.maxAgeSeconds if input.parameters.maxAgeSeconds

models contains r.name if {
	some r in input.resources
	r.type == "semantic-model"
}

unknown contains m if {
	some m in models
	not data.attestor.freshness[m]
}

stale contains m if {
	some m in models
	data.attestor.freshness[m].age_seconds > max_age
}

default allow := false

allow if {
	count(unknown) == 0
	count(stale) == 0
}

default reason := "all semantic models are fresh"

reason := sprintf("no freshness data for %v", [unknown]) if count(unknown) > 0

reason := sprintf("stale semantic models: %v", [stale]) if {
	count(unknown) == 0
	count(stale) > 0
}
