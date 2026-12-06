package rendering

import (
	"slices"

	article "pressprout/internal/content"
)

// SpacingSteps lists the steps of the theme's spacing scale besides "none",
// smallest first; it is empty for a theme without a scale. Editors choose
// from these and "none" for the space above and below blocks and rows.
func (r *Renderer) SpacingSteps() []string {
	steps := make([]string, 0, len(r.spacing))
	for _, step := range article.SpacingSteps {
		if _, ok := r.spacing[step]; ok && step != "none" {
			steps = append(steps, step)
		}
	}
	return steps
}

// offersSpacing reports whether the theme styles step. A theme with a scale
// always styles "none"; a theme without one styles nothing, so stored choices
// leave its pages exactly as they were.
func (r *Renderer) offersSpacing(step string) bool {
	if len(r.spacing) == 0 || step == "" {
		return false
	}
	_, ok := r.spacing[step]
	return ok || step == "none"
}

// spacingChoices reads the body's choices, keeping only the offered steps.
func (r *Renderer) spacingChoices(page Page) map[string]article.Spacing {
	if len(r.spacing) == 0 {
		return nil
	}
	choices := article.ReadSpacing(page.Body)
	for id, choice := range choices {
		if choice = choice.Only(r.offersSpacing); choice == (article.Spacing{}) {
			delete(choices, id)
		} else {
			choices[id] = choice
		}
	}
	return choices
}

func validSpacingScale(scale map[string]string) bool {
	for step := range scale {
		if step == "none" || !slices.Contains(article.SpacingSteps, step) {
			return false
		}
	}
	return true
}

// listView is a list with the class of its block; nested lists have none.
type listView struct {
	List  *article.List
	Class string
}

func spacedList(list *article.List, class string) listView { return listView{List: list, Class: class} }
