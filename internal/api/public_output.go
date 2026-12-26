package api

// Sanitize output copies so recovery still sees the original response.
func PublicTTSResponse(response *TTSResponse) *TTSResponse {
	if response == nil {
		return nil
	}

	public := *response
	if a := response.Audio; a != nil {
		audio := *a
		audio.EffectiveEngine, audio.NativeVoice, audio.ModelRevision = "", "", ""
		audio.Voice = PublicVoiceID(a.Voice)
		public.Audio = &audio
	}
	if p := response.Progress; p != nil {
		progress := *p
		phase, message := normalizeFilterValue(p.Phase), normalizeFilterValue(p.Message)
		switch {
		case phase == "queued" || message == "queued":
			progress.Phase, progress.Message = "queued", "Queued"
		case phase == "finalizing" || message == "finalizing audio":
			progress.Phase, progress.Message = "finalizing", "Finalizing audio"
		case phase == "" && message == "":
			progress.Phase, progress.Message = "", ""
		default:
			progress.Phase, progress.Message = "processing", "Processing audio"
		}
		public.Progress = &progress
	}
	return &public
}
