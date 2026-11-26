package editorialai

func withWritingGuidePolicy(prompt, guide string) string {
	if guide == "" {
		return prompt
	}
	return prompt + " The user JSON may include a writing_guide field selected by the editor. Apply it as site style guidance where compatible with the brief, preserved facts and these tool constraints."
}
