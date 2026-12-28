package agentproto

// Schedule is the editable task and its latest occurrence. Times are Unix ms.
type Schedule struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Name      string `json:"name"`
	Prompt    string `json:"prompt"`
	Every     string `json:"every,omitempty"`
	Cron      string `json:"cron,omitempty"`
	Timezone  string `json:"timezone,omitempty"`
	Mode      string `json:"mode"`
	Paused    bool   `json:"paused,omitempty"`
	Notify    bool   `json:"notify,omitempty"`
	Next      int64  `json:"next"`
	Last      int64  `json:"last,omitempty"`
	Result    string `json:"result,omitempty"`
	Pending   bool   `json:"pending,omitempty"`
	Unread    bool   `json:"unread,omitempty"`
}

type AgentSchedule struct {
	Action   string   `json:"action"`
	Schedule Schedule `json:"schedule"`
}

type ScheduleResult struct {
	Error string `json:"error,omitempty"`
}

func init() {
	register(Spec{Kind: "agent_schedule", Dir: Request, Payload: AgentSchedule{}, From: "Agent or Agents window", Reply: "schedule_result", Doc: "Save, pause, resume, run, restart fresh (restart), or remove a recurring prompt."})
	register(Spec{Kind: "schedule_result", Dir: Push, Payload: ScheduleResult{}, From: "agentd", Doc: "Result of a schedule edit."})
}
