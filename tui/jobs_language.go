package tui

import "libreshelf/jobs"

func (m *model) jobTitle(job jobs.Snapshot) string {
	return m.tr(jobs.TitleLabels(job))
}

func (m *model) jobPhase(phase string) string {
	return m.tr(jobs.PhaseLabels(phase))
}

func (m *model) jobMessage(job jobs.Snapshot) string {
	english, kazakh := job.MessageEN, job.MessageKK
	if english == "" {
		english = job.Message
	}
	if kazakh == "" {
		kazakh = job.Message
	}
	return m.tr(job.Message, english, kazakh)
}
