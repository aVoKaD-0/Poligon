package platform

import "net/http"

// routesV2 registers the operations added by contract 2.2. Patterns use the parameter
// names of the OpenAPI document, because request bodies are validated by route.
func (a *App) routesV2(api *http.ServeMux) {
	const p = "/api/v1/projects/{project_id}/"
	for pattern, fn := range map[string]endpoint{
		"POST " + p + "invitations":                                      a.invite,
		"POST " + p + "briefs":                                           a.createBrief,
		"GET " + p + "briefs":                                            a.listBriefs,
		"GET " + p + "briefs/{brief_id}":                                 a.getBrief,
		"PATCH " + p + "briefs/{brief_id}":                               a.replaceBrief,
		"POST " + p + "briefs/{brief_id}/submit":                         a.submitBrief,
		"POST " + p + "briefs/{brief_id}/fork":                           a.forkBrief,
		"POST " + p + "tester/analyze":                                   a.analyze,
		"GET " + p + "tester/jobs":                                       a.listJobs,
		"GET " + p + "tester/jobs/{job_id}":                              a.getTesterJob,
		"POST " + p + "tester/jobs/{job_id}/cancel":                      a.cancelJob,
		"GET " + p + "tester/profiles":                                   a.listProfiles,
		"GET " + p + "tester/profiles/{id}":                              a.getProfile,
		"POST " + p + "tester/refine":                                    a.refine,
		"POST " + p + "tester/plans":                                     a.createPlan,
		"GET " + p + "tester/plans":                                      a.listPlans,
		"GET " + p + "tester/plans/{id}":                                 a.getPlan,
		"PATCH " + p + "tester/plans/{id}":                               a.editPlan,
		"POST " + p + "tester/plans/{id}/validate":                       a.validatePlan,
		"POST " + p + "tester/plans/{id}/approve":                        a.approvePlan,
		"POST " + p + "tester/plans/{id}/publish":                        a.publishPlan,
		"POST " + p + "tester/plans/{id}/runs":                           a.runPlan,
		"POST " + p + "tester/plans/{id}/fork":                           a.forkPlan,
		"GET " + p + "tester/reviews/{id}":                               a.getReview,
		"POST " + p + "tester/explain":                                   a.explain,
		"GET " + p + "tester/summaries/{id}":                             a.getSummary,
		"POST " + p + "agents/{resource_id}/versions/{version_id}/check": a.checkAgent,
		"GET " + p + "connection-checks/{id}":                            a.getConnectionCheck,
		"POST " + p + "agent-builds":                                     a.requestBuild,
		"GET " + p + "agent-builds/{id}":                                 a.getBuild,
		"POST " + p + "orders":                                           a.offer,
		"GET " + p + "orders":                                            a.listSales,
		"GET " + p + "orders/{id}":                                       a.getSale,
		"POST " + p + "orders/{id}/accept":                               a.acceptSale,
		"POST " + p + "orders/{id}/changes":                              a.requestChanges,
		"POST " + p + "orders/{id}/payment":                              a.recordPayment,
		"POST " + p + "deployments":                                      a.deploy,
		"GET " + p + "deployments":                                       a.listDeployments,
		"GET " + p + "deployments/{id}":                                  a.getDeployment,
		"POST " + p + "deployments/{id}/revoke":                          a.revokeDeployment,
		"POST " + p + "deployments/{id}/rotate-key":                      a.rotateKey,
		"GET " + p + "usage":                                             a.usage,
	} {
		api.HandleFunc(pattern, a.wrap(fn))
	}
}
