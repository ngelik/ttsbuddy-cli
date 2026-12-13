package api

import "strings"

// PublicTTSResponse returns an output-only copy of a TTS response with backend
// runtime details removed, its voice ID converted to the public ID, and
// progress text reduced to known safe labels. The decoded response stays
// intact for request recovery and other internal decisions.
func PublicTTSResponse(response *TTSResponse) *TTSResponse {
	if response == nil {
		return nil
	}

	public := *response
	if response.Audio != nil {
		audio := *response.Audio
		audio.EffectiveEngine = ""
		audio.NativeVoice = ""
		audio.ModelRevision = ""
		audio.Voice = PublicVoiceID(audio.Voice)
		public.Audio = &audio
	}
	if response.Progress != nil {
		progress := *response.Progress
		phase := strings.ToLower(strings.TrimSpace(progress.Phase))
		message := strings.ToLower(strings.TrimSpace(progress.Message))
		switch {
		case phase == "queued" || message == "queued":
			progress.Phase = "queued"
			progress.Message = "Queued"
		case phase == "finalizing" || message == "finalizing audio":
			progress.Phase = "finalizing"
			progress.Message = "Finalizing audio"
		case phase == "" && message == "":
			progress.Phase = ""
			progress.Message = ""
		default:
			progress.Phase = "processing"
			progress.Message = "Processing audio"
		}
		public.Progress = &progress
	}
	return &public
}
