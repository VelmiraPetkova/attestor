# Example guarantee: only approved agents may use capabilities over models that
# contain personal data.
#
# Evaluated by Attestor at POST /v1/data/attestor/pii_access with the contract as input.
# Must evaluate to {"allow": bool, "reason": string}.
package attestor.pii_access

# Semantic models that contain personal data. In a real setup this comes from
# OPA bundle data (data.attestor.pii_models), not from the policy itself.
default pii_models := {"customers-v1"}

pii_models := data.attestor.pii_models if data.attestor.pii_models

# Agents approved to touch personal data.
default approved := {"compliance-agent"}

approved := data.attestor.pii_approved if data.attestor.pii_approved

touched contains r.name if {
	some r in input.resources
	r.type == "semantic-model"
	r.name in pii_models
}

# The agent's identity: the ServiceAccount if set, otherwise the free-form ID.
# Empty or missing identities fall back to "", which is never approved (fail-closed).
default agent := ""

agent := input.subject.serviceAccountName if input.subject.serviceAccountName != ""

agent := input.subject.id if {
	object.get(input.subject, "serviceAccountName", "") == ""
	input.subject.id != ""
}

default decision := {"allow": false, "reason": "not evaluated"}

decision := {"allow": true, "reason": "contract touches no personal data"} if count(touched) == 0

decision := {"allow": true, "reason": sprintf("%s is approved for personal data", [agent])} if {
	count(touched) > 0
	agent in approved
}

decision := {"allow": false, "reason": sprintf("%s may not access personal data in %v", [agent, touched])} if {
	count(touched) > 0
	not agent in approved
}

allow := decision.allow

reason := decision.reason
