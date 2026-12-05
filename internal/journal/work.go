package journal

// WorkName names the work in the background of the journal, its writer: the runner of
// internal/jobs keeps the attempts of each trace under it, by the key of its records.Job.
const WorkName = "journal.write"
