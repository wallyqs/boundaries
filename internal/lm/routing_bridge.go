// Native representation adaptation between the existing facade and typed v2 Core.
// Prefixes, catalog selection, ambiguity, defaults and errors are decided in IR.
package lm

import "strings"

func routingStringMap(input map[string]any) map[string]string {
	out := make(map[string]string, len(input))
	for key, value := range input {
		out[key] = value.(string)
	}
	return out
}

func routingTableInput() RoutingTables {
	rules := []RoutingRule{}
	for _, value := range *rt_rows("rules") {
		rules = append(rules, RoutingRule{Prefix: rt_field(value, "prefix"), Provider: rt_field(value, "provider")})
	}
	return RoutingTables{Aliases: routingStringMap(rt_table("aliases")), Providers: routingStringMap(rt_table("providers")), Litellm: routingStringMap(rt_table("litellm")), Rules: rules}
}

var routingTables = routingTableInput()

func routingCatalogInput(input *[]any) []CatalogEntry {
	out := []CatalogEntry{}
	for _, value := range *input {
		aliases := []string{}
		for _, alias := range *rt_items(value, "aliases") {
			if text, ok := alias.(string); ok {
				aliases = append(aliases, text)
			}
		}
		out = append(out, CatalogEntry{Id: rt_field(value, "id"), Provider: rt_field(value, "provider"), Aliases: aliases})
	}
	return out
}

func routingResultOutput(result RouteResult) map[string]any {
	if result.Ok {
		return map[string]any{"provider": result.Provider, "model": result.Model, "source": result.Source}
	}
	failure := map[string]any{"type": result.ErrorType, "code": result.ErrorCode, "model": result.Model, "message": result.ErrorMessage}
	if len(result.Providers) > 0 {
		failure["providers"] = result.Providers
	}
	return map[string]any{"error": failure}
}

func lm_resolve_model(model string, catalog *[]any) map[string]any {
	return lm_resolve_model_explained(model, catalog, catalog != nil && len(*catalog) > 0, routingTables)
}

// lm_resolve_model_explained is the resolution with the reference's
// explanation of a failure; supplied says whether a catalog was given.
func lm_resolve_model_explained(model string, catalog *[]any, supplied bool, routes RoutingTables) map[string]any {
	if catalog == nil {
		catalog = &[]any{}
	}
	entries := routingCatalogInput(catalog)
	// The known providers are the routes' own (declared providers included
	// under managed auth), as the reference lists its router's adapters.
	known := map[string]any{}
	for name, id := range routes.Providers {
		known[name] = id
	}
	data := map[string]any{"providers": known}
	explained := PublicRouteExplained(model, entries, supplied, data, routes)
	if explained.Failure != nil {
		return routingResultOutput(RoutingResolveModel(model, entries, routes))
	}
	return routingResultOutput(explained.Value)
}

func lm_resolve_openai_chat_model(model string) map[string]any {
	result := RoutingResolveOpenaiChatModel(model, routingTables)
	if result.Ok {
		return routingResultOutput(result)
	}
	if _, rest, slashed := strings.Cut(model, "/"); !strings.Contains(model, ":") && slashed && rest != "" {
		if refusal := PublicRouteLitellmRefusal(model, tables); refusal.Failure == nil {
			result.ErrorMessage = refusal.Value
		}
		return routingResultOutput(result)
	}
	none := []any{}
	return lm_resolve_model_explained(model, &none, false, routingTables)
}
