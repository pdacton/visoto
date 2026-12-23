package chat

import "context"

// tier is how much work one question may cost. Both tiers answer from the
// whole endpoint with the same prompt; they differ in how long they may look.
type tier struct {
	maxSteps   int    // model turns per question; the last answers without tools
	maxInput   int    // prompt tokens, summed over the turns, after which the next turn is the last
	toolResult int    // bytes of one tool result the model sees
	history    int    // earlier messages sent along
	effort     string // reasoning effort, for providers that take one
	tools      []string
}

// basicTools find and read; they answer nearly every question. The others are
// overviews with long results, worth their tokens only in the full tier.
var basicTools = []string{"search_by_label", "find_datasets", "describe", "run_sparql_query", "visoto_help"}

var (
	// basicTier is what the instance pays for by default.
	basicTier = tier{maxSteps: 8, maxInput: 60_000, toolResult: 6 << 10, history: 6, effort: "low", tools: basicTools}
	// fullTier is for premium models and for callers paying with their own key.
	fullTier = tier{maxSteps: 16, maxInput: 250_000, toolResult: 16 << 10, history: 12, effort: "medium",
		tools: append([]string{"discover_classes", "list_named_graphs", "count_instances", "class_trends"}, basicTools...)}
)

// tier follows from who pays: nothing extra to configure.
func (c choice) tier() tier {
	if c.own || c.model.Premium {
		return fullTier
	}
	return basicTier
}

// spent reports whether the next turn must be the last.
func (t tier) spent(st stepState) bool {
	return st.Step >= t.maxSteps-1 || st.In >= t.maxInput
}

func (t tier) allows(tool string) bool {
	for _, name := range t.tools {
		if name == tool {
			return true
		}
	}
	return false
}

// runner runs the tier's tools on the conversation's endpoint. The model never
// names an endpoint, so it cannot wander off to another one.
func (t tier) runner(host ToolHost, endpoint string) toolRunner {
	return func(ctx context.Context, name string, args map[string]any) (string, bool) {
		if !t.allows(name) {
			return "no such tool: " + name, true
		}
		pinned := map[string]any{"endpoint": endpoint}
		for k, v := range args {
			if k != "endpoint" {
				pinned[k] = v
			}
		}
		return host.ChatCall(ctx, name, pinned)
	}
}

// TierTools lists the tools of the basic and the full tier, for the
// evaluation in tests/otto.
func TierTools() (basic, full []string) { return basicTier.tools, fullTier.tools }
