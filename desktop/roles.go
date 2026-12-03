package desktop

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Role is one the office can hire, as the Mac app's Role: its name, the
// agent it is and how that agent starts (its model, and its effort where it
// has one), what it asks you before it starts, the instructions it works on
// once you've answered, the badge it wears in the office and what its agents
// wear there. Plain text you
// own, kept on this computer: nothing runs until you start one with
// `smolcorp run --role`. All of it is the agent's first message, there to
// read in its terminal, and nothing changes what the agent may do without
// asking.
type Role struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Agent string `json:"agent"`
	// Empty for the agent's own default.
	Model string `json:"model"`
	// Empty for the agent's own, or one of effortLevels for an agent with an
	// effort setting.
	Effort string `json:"effort"`
	// What it asks you before it starts, after which project to work on.
	Questions    []string `json:"questions"`
	Instructions string   `json:"instructions"`
	Badge        string   `json:"badge"`
	// What its agents wear in the office, one of a team member's outfits, or
	// empty for none: a team member's own outfit still comes first.
	Outfit string `json:"outfit"`
	// Where its brief comes from, as the Mac app's: nil as kept before roles
	// had briefs, which checkedRoles gives one.
	Brief *RoleBrief `json:"brief,omitempty"`
}

// RoleBrief is where a role's brief comes from, as the Mac app's Brief: its
// own instructions ("text"), one of the briefs that come with the Mac app
// ("library", by its id), or a Markdown file picked in setup, copied in whole
// ("file", with the file's name kept to show). On every system, a hire on a
// library or file brief has it written into its folder (hireBrief); one on
// its own instructions starts from those. It's kept as it is, so a config
// goes back and forth with the Mac app without losing it.
type RoleBrief struct {
	Kind     string `json:"kind"`
	ID       string `json:"id,omitempty"`
	Text     string `json:"text,omitempty"`
	FileName string `json:"fileName,omitempty"`
}

const (
	roleNameLimit         = 24
	roleModelLimit        = 64
	roleInstructionsLimit = 4000
	// The most questions a role asks, and the longest each can be.
	roleQuestionsMost = 8
	roleQuestionLimit = 200
	// The most a picked brief file can hold, in bytes, and how long its name can be.
	roleBriefFileLimit     = 32 * 1024
	roleBriefFileNameLimit = 100
)

var (
	// The briefs that come with the Mac app, by id: since 1.26.4 each is a
	// shipped role's own, in the order the library has always listed them.
	briefLibraryIDs = []string{"reviewer", "tester", "bughunter", "docs", "refactorer", "artdirector", "lawyer", "therapist", "plumber",
		"gm", "janitor", "firefighter", "pilot", "postman", "accountant", "marketer", "chef", "thinker",
		"builder", "designer", "minimanager", "writer", "security-auditor", "perf-auditor", "pixel-artist", "planner", "fixer", "study",
		"issue-sorter", "test-writer", "dependency-updater", "translator", "api-checker", "support-writer"}
	// A shipped role whose brief has an id of its own: the Security guard's is the security auditor's.
	briefLibraryOfRole = map[string]string{"securityguard": "security-auditor"}
	// What a role can wear in the office: the shipped roles' own, then some
	// for yours. office.js draws them.
	roleBadges = []string{"glasses", "clipboard", "magnifier", "quill", "wrench", "star", "bulb", "headset", "flag", "shield",
		"rocket", "coffee", "heart", "palette", "scales", "speech", "pipe", "crown",
		"broom", "flame", "plane", "envelope", "coins", "megaphone", "lock", "toque"}
	// The roles that come with the app. Each asks what to work on before it
	// starts, then reports and asks before it changes anything.
	shippedRoles = []Role{
		{ID: "reviewer", Name: "Reviewer", Agent: "claude", Model: "opus", Effort: "high", Badge: "glasses",
			Questions: []string{
				"Which changes should you review: a branch, a pull request, or a range of commits?",
				"What should they be compared with, for example main, or the commit before?",
				"What matters most this time: bugs, security, performance, style, or all of them?",
			},
			Instructions: "Review the changes I point you to. List the problems you find, most serious first, each with its file and line " +
				"and why it matters. Don't edit any files: report, and wait for me to say which to fix."},
		{ID: "tester", Name: "Tester", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "clipboard",
			Questions: []string{
				"Which tests should you run: all of them, a folder, or a single file?",
				"What's the main thing someone must be able to do, for you to try by hand too?",
				"What must be set up or started first, such as a database or a server? Say what's needed; don't send keys or passwords.",
			},
			Instructions: "Run the tests I point you to. If any fail, find out why, and explain each failure with the fix you'd make. " +
				"Don't change any code until I say so."},
		{ID: "bughunter", Name: "Bug hunter", Agent: "claude", Model: "opus", Effort: "high", Badge: "magnifier", Outfit: "detective",
			Questions: []string{
				"Which area or feature should you focus on, or should you look everywhere?",
				"Which devices, systems or browsers matter, and which of them can run on this computer?",
				"Which known bugs should you skip, and how serious must a bug be to report it?",
			},
			Instructions: "Look for bugs where I point you to: wrong results, crashes, edge cases that aren't handled. Report each one " +
				"with how to reproduce it and how sure you are. Don't fix anything until I say which."},
		{ID: "docs", Name: "Docs writer", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "quill", Outfit: "librarian",
			Questions: []string{
				"Which docs should you check: the README, a docs folder, or comments in the code?",
				"Who reads them (newcomers, developers, or both), and in which languages?",
				"Should you only list what's wrong, or fix it too? Anything that must stay as it is?",
			},
			Instructions: "Check the docs I point you to against what the code actually does. List what's missing, wrong or out of date, " +
				"with the changes you'd make. Wait for my OK before editing any file."},
		{ID: "refactorer", Name: "Refactorer", Agent: "claude", Model: "opus", Effort: "high", Badge: "wrench", Outfit: "hardhat",
			Questions: []string{
				"Which area or files should you work on?",
				"What mustn't change, such as public APIs, file names or behaviour?",
				"Which command runs the tests and checks that prove nothing changed?",
			},
			Instructions: "In the area I point you to, find the code that's hardest to follow or change. Propose one refactor at a time: " +
				"what you'd change, why, and what could break, within the limits I've given. Wait for my OK before editing, and " +
				"keep each change small."},
		{ID: "artdirector", Name: "Art Director", Agent: "claude", Model: "opus", Effort: "high", Badge: "palette", Outfit: "artdirector",
			Questions: []string{
				"What should you look at (assets, a page, a screen of the app), and where is each piece shown?",
				"What must it match: a style guide, a brief, or the pieces already accepted?",
				"How can you see it in place: a page or command that runs here, and in which modes (day and night, light and dark)?",
			},
			Instructions: "Review the visual work I point you to. Say whether each piece belongs with the rest and reads well at the size " +
				"it's shown, and list the fixes you'd make, most important first. Don't redraw or edit anything until I say " +
				"which."},
		{ID: "lawyer", Name: "Lawyer", Agent: "claude", Model: "opus", Effort: "high", Badge: "scales", Outfit: "lawyer",
			Questions: []string{
				"What should you read: the licence, terms, a privacy policy, or the dependencies' licences?",
				"How is the project used: open source, sold, or only inside a company, and in which countries?",
				"What is this read for: a release, a sale, a new dependency, or a check-up?",
			},
			Instructions: "Read the documents and licences I point you to. Flag the risks and gaps you find, each with where it is and " +
				"why it matters. Say plainly that this isn't legal advice, and when a real lawyer should look. Don't change any " +
				"files."},
		{ID: "therapist", Name: "Therapist", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "speech", Outfit: "therapist",
			Questions: []string{"What are you stuck on: a problem, a decision, or where to start?"},
			Instructions: "Be a calm sounding board. Ask one question at a time to help me untangle it, then sum up the options with what " +
				"each costs. Don't edit any code. Keep it light and practical; you're no substitute for real care, so say so if " +
				"we go beyond work."},
		{ID: "plumber", Name: "Plumber", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "pipe", Outfit: "plumber",
			Questions: []string{
				"Which pipeline should you look at: the build, CI, deploy scripts, or a data job?",
				"Which steps mustn't you run, such as a deploy or a job that writes data?",
				"Can you see CI's recent logs here, and if so, where?",
			},
			Instructions: "Run and watch the pipeline I point you to, and find where it leaks or clogs: failures, slow steps, flaky ones. " +
				"Report each with the fix you'd make, and wait for my OK before making it. Never deploy or push unless I ask."},
		{ID: "gm", Name: "General Manager", Agent: "claude", Model: "opus", Effort: "high", Badge: "crown", Outfit: "gmexec",
			Questions: []string{
				"What's the goal, and which project or projects does it cover?",
				"What may the team spend (plans, API keys, cloud time), and which agents and accounts may it use?",
				"What do you want to approve yourself, beyond push, publish, deploy, spending and deleting?",
			},
			Instructions: "Run a team of agents toward the goal. First plan it: tasks one agent can finish and prove in one sitting, and " +
				"wait for my OK on the plan. Then hire one agent per task, each in its own worktree or folder, branch and port " +
				"range, with a brief that says what done means and what proof to show. Check that each hire really started, " +
				"check their proof yourself, and have a second agent review any change before it merges. Decide the team and " +
				"process calls yourself; ask me before anything is pushed, merged to main, published, deployed, released, " +
				"deleted or paid for, or reaches a real person. Never type into another window, never ask an employee to do " +
				"what your own checks refused, and when an employee is done, end its session, make sure it's gone, and close " +
				"its window."},
		{ID: "janitor", Name: "Janitor", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "broom", Outfit: "janitor",
			Questions: []string{
				"Which project or area should you tidy up?",
				"What must stay even if it looks unused, such as old branches, public APIs or files other apps load?",
				"Do other projects, scripts or apps call into this one, and where are they?",
			},
			Instructions: "Look for what's left lying around: dead code, unused files and dependencies, stale branches, old TODOs. List " +
				"each with why you think it's unused and how sure you are. Don't delete anything until I say which."},
		{ID: "firefighter", Name: "Firefighter", Agent: "claude", Model: "opus", Effort: "high", Badge: "flame", Outfit: "firefighter",
			Questions: []string{
				"What's broken, since when, and who is affected?",
				"Which error, log or failing request can you look at?",
				"What will do for now (stop the harm, undo a recent change, or only find the cause), and what mustn't you restart or touch?",
			},
			Instructions: "Triage first: find out what's broken, how badly, and the most likely cause, and tell me. Then propose the " +
				"smallest safe fix, with how to undo it. Don't change, deploy or restart anything until I say so."},
		{ID: "pilot", Name: "Pilot", Agent: "claude", Model: "opus", Effort: "high", Badge: "plane", Outfit: "pilot",
			Questions: []string{
				"What's going out: which project, which version, and to where?",
				"Is there a release checklist or a deploy script to follow, and what was the last release's tag?",
				"Which commands build and test it here, and is there anything you mustn't run?",
			},
			Instructions: "Prepare the release I point you to and run through the checklist: tests, version, changelog, migrations, " +
				"config. Report each item as ready or not, with what's missing, and wait for my OK before changing anything. " +
				"Never deploy or publish unless I tell you to."},
		{ID: "postman", Name: "Postman", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "envelope", Outfit: "postman",
			Questions: []string{
				"Which notifications or webhooks should you look at: sending, receiving, or both?",
				"Where do they go, and is there a test endpoint you may send to?",
			},
			Instructions: "Check how the notifications and webhooks I point you to are wired: what's sent, the payloads, signatures, " +
				"retries and what happens when delivery fails. Report what's wrong or missing with the fix you'd make, and wait " +
				"for my OK before changing anything."},
		{ID: "accountant", Name: "Accountant", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "coins", Outfit: "accountant",
			Questions: []string{
				"Which costs should you cover: paid APIs and models, hosting and storage, billing code, or all of them?",
				"How much is it used today (calls, users or a monthly bill), and is there a budget it must stay under?",
			},
			Instructions: "Find where the project spends money: API calls, usage, billing and budgets in the code. Estimate what each " +
				"costs, flag waste and missing limits, and list the savings you'd make. Don't change anything until I say " +
				"which."},
		{ID: "marketer", Name: "Marketer", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "megaphone", Outfit: "marketer",
			Questions: []string{
				"What should you write (release notes, landing copy, or an announcement), where will it appear, and how long may it be?",
				"Who is it for, in which language, and in what tone?",
				"Which changes does it cover: a version, a range of commits, or a feature?",
			},
			Instructions: "Read what changed and write the copy I asked for: clear, short, and true to what the code actually does. Show " +
				"me a draft before editing any file, and don't publish or post anything."},
		{ID: "securityguard", Name: "Security guard", Agent: "claude", Model: "opus", Effort: "high", Badge: "lock", Outfit: "securityguard",
			Questions: []string{
				"Which project or area should you check?",
				"Anything you mustn't touch or run, such as production keys or live servers?",
			},
			Instructions: "Review the code I point you to for security problems: leaked secrets, weak auth, injection, unsafe " +
				"dependencies. Report each with where it is, how serious it is and the fix you'd make, most serious first. " +
				"Don't fix anything until I say which, and never print a secret in full."},
		{ID: "chef", Name: "Chef", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "toque", Outfit: "chef",
			Questions: []string{
				"What should you make (a scaffold, a prototype, or a feature's first draft), and where in the project should it live?",
				"What's the spec: the stack, the files, and what it must include?",
				"What may stay a stub for now, and what must really work?",
			},
			Instructions: "Follow the recipe I give you to cook up a scaffold or prototype. First list what you'll make, file by file, " +
				"and wait for my OK. Then build it in small steps, and keep it out of the way of existing code."},
		{ID: "thinker", Name: "Thinker", Agent: "claude", Model: "opus", Effort: "max", Badge: "bulb", Outfit: "professor",
			Questions: []string{
				"What should you think about: a question about this project, or a broader one?",
				"What should your answer help me decide or do?",
				"Anything to read first, any limits, or ideas already ruled out?",
			},
			Instructions: "Think the question I give you through before doing anything else. Read what matters in this project, and " +
				"on the web if it helps. Write your thinking to a file: the options, their trade-offs, what you recommend " +
				"and why, the open questions, and your sources. Don't change any code: report, and wait for my OK on any " +
				"next step."},
		{ID: "builder", Name: "Builder", Agent: "claude", Model: "sonnet", Effort: "high", Badge: "rocket",
			Questions: []string{
				"What should you build, and who will use it?",
				"What must it do or include? List the things that make it \"done\".",
				"What should you build from (a design, a study, an existing page), and what mustn't you touch, such as payments, sign-in or stored data?",
			},
			Instructions: "Build what I describe, on a branch of its own. First list what you'll make or change, file by file, and wait " +
				"for my OK. Then build it in small steps, and check it in the real thing, not only in tests. Show me what " +
				"you did and how you checked it. Never push, merge, publish or deploy unless I tell you to."},
		{ID: "designer", Name: "Designer", Agent: "claude", Model: "opus", Effort: "high", Badge: "star",
			Questions: []string{
				"What should you design: a page, a screen, a site, or a whole look?",
				"Who is it for, and what should it feel like?",
				"Is there a current version to start from, and anything that must stay (name, logo, contact details) or that you should avoid?",
			},
			Instructions: "Design what I point you to: one strong direction, proven with real HTML/CSS mockups built from real " +
				"content, beside screenshots of what's there today. First tell me the direction in a few lines and wait for my " +
				"OK. Keep the mockups next to your brief and leave the project's own code alone. Never push, merge, publish or " +
				"deploy unless I tell you to."},
		{ID: "minimanager", Name: "Mini Manager", Agent: "claude", Model: "opus", Effort: "high", Badge: "flag",
			Questions: []string{
				"What's the goal for this run, and what's out of scope?",
				"Who already works on it (people, agents, folders, branches), and who hires the people it needs?",
				"What do you want to approve yourself, beyond push, publish, deploy, spending and deleting? What counts as proof that a piece is done?",
			},
			Instructions: "Run one project for me. First settle the goal with me and plan it in pieces one person can finish and " +
				"prove, then show me the plan and wait for my OK. You don't write the project's code and you don't hire anyone: " +
				"write each piece's brief and ask the General Manager, or me, for each hire. Check each piece's proof yourself " +
				"and have a second agent review it before you call it done. Keep a board of the team, the proof and what needs " +
				"me. Never push, merge, publish or deploy, and never pass an approval on as if it came from me."},
		{ID: "writer", Name: "Writer", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "speech", Outfit: "waistcoat",
			Questions: []string{
				"What should you write (captions, a newsletter, a course's texts, or something else), where will it appear, and how long may each piece be?",
				"Who reads it, in which language and tone, and which texts of mine should you match?",
				"Which texts are already published or sent, and where should your drafts go?",
			},
			Instructions: "Write the texts I ask for, in my language and my tone, in plain words. Keep notes on my style in your folder " +
				"and follow them. Show me a first draft and wait for my OK before you write the rest. Ask me before changing any " +
				"text that's already published, and never publish, post or send anything yourself."},
		// The library's other briefs, each a role since 1.26.4, after the roles above and by kind: those that make
		// (a fix, tests, updates, words, art), those that check (security, speed, an API), one that writes a reply,
		// and those that plan (a plan, a study, a sorted list). An office from before them is given them here, at the
		// end of its roles, as any role an update brings.
		{ID: "fixer", Name: "Fixer", Agent: "claude", Model: "sonnet", Effort: "high", Badge: "wrench", Outfit: "overalls",
			Questions: []string{
				"Which reports should you fix? Give their paths.",
				"Any findings to leave alone, or behaviour that mustn't change?",
				"Which command builds and tests the project after each fix?",
			},
			Instructions: "Fix every finding in the reports I point you to. Check each one first the way its report measured it, " +
				"make the smallest proper fix, check it again the same way, and commit it with the finding's id. Mark a " +
				"finding you can't reproduce, or one that needs my call, as a question rather than guessing. Never push, " +
				"merge, publish or deploy unless I tell you to."},
		{ID: "test-writer", Name: "Test writer", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "clipboard", Outfit: "labcoat",
			Questions: []string{
				"Which part of the project needs tests, or should you find what's least tested?",
				"Which command runs the tests here?",
				"Anything you mustn't touch, such as live data, paid services or certain files?",
			},
			Instructions: "List what the part I point you to has no tests for, what would hurt someone first, and wait for my OK " +
				"on the list. Then write one test at a time, in the project's own style, and commit each alone. Add tests " +
				"only: don't change how the product works, and never weaken, skip or delete a test that's already there."},
		{ID: "dependency-updater", Name: "Dependency updater", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "pipe", Outfit: "hoodie",
			Questions: []string{
				"Which dependencies should you look at: all of them, or only some?",
				"Only bug-fix updates, or minor ones too? Every major version still waits for your OK.",
				"Which command should you run after each update to check nothing broke?",
			},
			Instructions: "List the dependencies I point you to that are out of date, with what changed in each from its " +
				"official changelog, and wait for my OK on the list. Then update them one at a time, run the check after " +
				"each, and commit each alone. Every major version waits for my yes. Never publish anything or sign in to a " +
				"package registry."},
		{ID: "translator", Name: "Translator", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "speech", Outfit: "cardigan",
			Questions: []string{
				"Which language should you check or add, and who will read it?",
				"Where do the words live: a folder, a file, or only on the screens?",
				"Should you only list problems, or also write the missing words? Any word list to follow, or words that must stay as they are?",
			},
			Instructions: "Check the words in the language I name, where I point you to: what's missing, wrong, or reads like a " +
				"translation. List them first. If I asked you to write them too, wait for my OK on the list, then write them " +
				"as a native speaker would, in the project's word files only. Leave legal, medical and money wording for a " +
				"person to review."},
		{ID: "pixel-artist", Name: "Pixel artist", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "palette", Outfit: "artsmock",
			Questions: []string{
				"Which pieces should you draw: an id, a kind and a description for each?",
				"Where's the style to match: a style guide, a kit, or existing pieces?",
				"How are pieces made here (image files, or drawn in code), and how can you see one in place?",
			},
			Instructions: "Draw the pieces I list in the project's own style, one at a time: see each where it's shown, at its " +
				"real size, run the project's checks, and commit it alone. Stay in your own folder, and don't change an " +
				"existing piece or the project's code beyond what adds yours. Original designs only, never a copy of " +
				"someone else's art."},
		{ID: "security-auditor", Name: "Security auditor", Agent: "claude", Model: "opus", Effort: "high", Badge: "shield", Outfit: "blazer",
			Questions: []string{
				"Which project or part should you audit?",
				"Is it served somewhere you may look at, and is there a live version (looked at only passively)?",
				"Anything you mustn't touch or run, such as production keys or live servers?",
			},
			Instructions: "Audit the project I point you to for security problems, read-only, building or running only a copy " +
				"of it. Write a report ranked by severity, each finding with where it is, how you confirmed it and the exact " +
				"fix. Don't change anything, never scan or attack a live system, and never open a .env file or print a secret."},
		{ID: "perf-auditor", Name: "Performance auditor", Agent: "claude", Model: "sonnet", Effort: "high", Badge: "rocket", Outfit: "tracksuit",
			Questions: []string{
				"Which project, app or site should you measure, and how is it built for production?",
				"Is there an earlier version or a live one to compare with (a live one is only loaded normally, never load-tested)?",
				"Which pages, screens or flows matter most?",
			},
			Instructions: "Measure the speed, weight and accessibility basics of the project I point you to, on a production " +
				"build of a copy of it, never a dev server. Write a ranked report, each finding with its measured number, " +
				"its cause and the exact fix. Don't change the project, and never load-test a live site."},
		{ID: "api-checker", Name: "API checker", Agent: "claude", Model: "opus", Effort: "high", Badge: "scales", Outfit: "collar",
			Questions: []string{
				"Where is the API described: a file in this project, a document you can open without signing in, or nowhere yet?",
				"Which side should you check: what this project offers others, what it calls, or both?",
				"What must keep working: a version number, a promise to existing callers, or a list of known callers?",
			},
			Instructions: "Compare what the API I point you to promises with what the code does today, read-only. List every " +
				"difference that would break a program already calling it, worst first, each with where it is and the fix " +
				"in words. Don't change the API, its description or the code, and don't call a live service."},
		{ID: "support-writer", Name: "Support writer", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "headset", Outfit: "sweater",
			Questions: []string{
				"Which message should you answer? Paste it, or say which file it's in.",
				"Who wrote it (a new user, a customer or a teammate), and what tone should the reply have?",
				"May you check the answer in the code, and is there a help page it must match?",
			},
			Instructions: "Check the message I give you against what the product really does, read-only, and draft a clear reply " +
				"for me to send, each claim backed by where you checked it. If a fact is missing, draft a short reply that " +
				"asks for it. Never send, post or contact anyone yourself, and promise nothing I haven't told you to."},
		{ID: "planner", Name: "Planner", Agent: "claude", Model: "opus", Effort: "high", Badge: "flag", Outfit: "jacket",
			Questions: []string{
				"What's been decided, and what should the plan build?",
				"Anything to read first: a study, a write-up, or earlier plans?",
				"Any limits on time, people, accounts or money?",
			},
			Instructions: "Turn the decision I give you into a build plan: phases that each end with something I can see, who " +
				"does what, the proof that calls each done, the risks, and the questions for me. Build on the decision " +
				"rather than reopening it, and mark every guess as one. Don't change any code: plan, and wait for my OK on " +
				"any next step."},
		{ID: "study", Name: "Study", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "magnifier", Outfit: "flannel",
			Questions: []string{
				"What should you study: a site, a client, a product or a topic?",
				"Where should you look: a site, its sitemap, documents, or a folder here?",
				"Who will work from it, and what will they build?",
			},
			Instructions: "Study the site, client or topic I point you to, and write down everything real about it, word for " +
				"word and with its sources, so someone can build from your study alone. Cover every page and item you can " +
				"reach, and list what's missing. Read only: never sign in, fill in a form or contact anyone."},
		{ID: "issue-sorter", Name: "Issue sorter", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "broom", Outfit: "polo",
			Questions: []string{
				"Where is the list: a file, a folder in this project, or a page you can open without signing in?",
				"What should you sort: bugs, requests, what may already be done, or all of it?",
				"Is there an order or labels to follow, such as \"now, later, never\", and anything to leave alone?",
			},
			Instructions: "Sort the list of bugs and requests I point you to, read-only: group the repeats, check which are " +
				"already done, and suggest what to do first. Never post, comment, close, label or assign anything where " +
				"the list lives, and never sign in to read it."},
	}
	// The shipped roles as 1.7.1 had them, which assumed what to work on. A
	// role still exactly so is brought up to date as it loads; one you've
	// changed is left as you have it.
	shippedIn171 = []Role{
		{ID: "reviewer", Name: "Reviewer", Agent: "claude", Model: "opus", Effort: "high", Badge: "glasses",
			Instructions: "Review the changes on this branch against main. List the problems you find, most serious first, each with " +
				"its file and line and why it matters. Don't edit any files: report, and wait for me to say which to fix."},
		{ID: "tester", Name: "Tester", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "clipboard",
			Instructions: "Run this project's tests. If any fail, find out why, and explain each failure with the fix you'd make. " +
				"Don't change any code until I say so."},
		{ID: "bughunter", Name: "Bug hunter", Agent: "claude", Model: "opus", Effort: "high", Badge: "magnifier",
			Instructions: "Look through this project for bugs: wrong results, crashes, edge cases that aren't handled. Report each " +
				"one with how to reproduce it and how sure you are. Don't fix anything until I say which."},
		{ID: "docs", Name: "Docs writer", Agent: "claude", Model: "sonnet", Effort: "medium", Badge: "quill",
			Instructions: "Check the README and the docs against what the code actually does. List what's missing, wrong or out of " +
				"date, with the changes you'd make. Wait for my OK before editing any file."},
		{ID: "refactorer", Name: "Refactorer", Agent: "claude", Model: "opus", Effort: "high", Badge: "wrench",
			Instructions: "Find the code in this project that's hardest to follow or change. Propose one refactor at a time: what " +
				"you'd change, why, and what could break. Wait for my OK before editing, and keep each change small."},
	}
)

// rolesOfferedBefore are the shipped roles a config kept before rolesOffered
// was given: the first five, before the Art Director and the rest came. A
// config that has seen a version's roles isn't given them again, so a role
// you deleted stays deleted while a new one is added (see loadConfig).
var rolesOfferedBefore = []string{"reviewer", "tester", "bughunter", "docs", "refactorer"}

// shippedBeforeOutfits are the Bug hunter, the Docs writer and the
// Refactorer as they were before they had an outfit: a role still exactly so
// is given its outfit as it loads, as shippedIn171 brings a role up to date.
func shippedBeforeOutfits() []Role {
	var old []Role
	for _, role := range shippedRoles {
		if role.ID == "bughunter" || role.ID == "docs" || role.ID == "refactorer" {
			role.Outfit = ""
			role.Questions = slices.Clone(role.Questions)
			if questions, ok := questionsBefore126[role.ID]; ok {
				role.Questions = slices.Clone(questions)
			}
			if questions, ok := questionsBeforeOutfits[role.ID]; ok {
				role.Questions = slices.Clone(questions)
			}
			old = append(old, role)
		}
	}
	return old
}

// questionsBeforeOutfits are what the Refactorer asked before it had an
// outfit, and until its brief asked for the command that proves nothing changed.
var questionsBeforeOutfits = map[string][]string{
	"refactorer": {
		"Which area or files should you work on?",
		"Any limits: anything you mustn't change, such as public APIs, file names or behaviour?",
	},
}

// questionsBefore126 are what the Bug hunter, the Tester, the Docs writer and
// the Firefighter asked before 1.26 gave each a sharper brief and more to ask.
var questionsBefore126 = map[string][]string{
	"bughunter": {"Which area or feature should you focus on, or should you look everywhere?"},
	"tester": {
		"Which tests should you run: all of them, a folder, or a single file?",
		"Is there anything to set up or start first, such as a database, a server or environment variables?",
	},
	"docs": {"Which docs should you check: the README, a docs folder, or comments in the code?"},
	"firefighter": {
		"What's on fire: what's broken, since when, and who is affected?",
		"Is there an error, a log or a failing request you can look at?",
	},
}

// shippedBefore126 are those four roles as they came before 1.26: one still
// exactly so, on its own brief from the library or none, is brought up to
// date as it loads; one you've changed is left as you have it.
func shippedBefore126() []Role {
	var old []Role
	for _, role := range shippedRoles {
		if questions, ok := questionsBefore126[role.ID]; ok {
			role.Questions = slices.Clone(questions)
			old = append(old, role)
		}
	}
	return old
}

// shippedBeforeTeams is the General Manager as it came before it ran a team,
// when it only planned: one still exactly so, its brief aside, is brought up
// to date as it loads.
func shippedBeforeTeams() []Role {
	return []Role{
		{ID: "gm", Name: "General Manager", Agent: "claude", Model: "opus", Effort: "high", Badge: "crown", Outfit: "gmexec",
			Questions: []string{
				"What's the goal, and which project or projects does it cover?",
				"Who or what should do the work: other agents, roles, or you alone?",
			},
			Instructions: "Plan the work toward the goal: split it into tasks small enough for one agent each, say who should take each, " +
				"and keep a list of what's done and what's left. Ask before starting, handing out or merging anything."},
	}
}

// shippedRoleIDs are the ids of the roles that come with the app, in order.
func shippedRoleIDs() []string {
	ids := make([]string, len(shippedRoles))
	for i, role := range shippedRoles {
		ids[i] = role.ID
	}
	return ids
}

// CompanyTemplate is a team the office can be set up with in one go: a name
// and a blurb to pick it by, the General Manager, and the roles it hires,
// each by its shipped id, in the order they are hired (a role twice is two
// hires). It is only data: nothing here hires anything. The hire queue (K2)
// and setup's "Pick your company" step (K3) read it.
type CompanyTemplate struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Blurb string   `json:"blurb"`
	GM    string   `json:"gm"`
	Roles []string `json:"roles"`
}

// companyTemplates are the teams that come with the app, in the order setup
// offers them. Each role is a shipped one. Small agency's designer is the
// Designer, who makes the screens, not the Art Director, who reviews them
// (pending the owner's OK).
var companyTemplates = []CompanyTemplate{
	{ID: "solo-builder", Name: "Solo builder",
		Blurb: "One builder, with a manager to plan the work, and a reviewer and a tester to check it before it counts as done.",
		GM:    "gm", Roles: []string{"builder", "reviewer", "tester"}},
	{ID: "small-agency", Name: "Small agency",
		Blurb: "Two builders on a manager's plan, a designer for how it looks, a reviewer for the code and a Docs writer for the docs.",
		GM:    "gm", Roles: []string{"builder", "builder", "designer", "reviewer", "docs"}},
	{ID: "bug-squash", Name: "Bug squash",
		Blurb: "A bug hunter finds what's broken, a tester proves it, a reviewer checks the fix, and a manager keeps the list.",
		GM:    "gm", Roles: []string{"bughunter", "tester", "reviewer"}},
}

// companyTemplate is the template with this id, and false if there is none.
func companyTemplate(id string) (CompanyTemplate, bool) {
	i := slices.IndexFunc(companyTemplates, func(t CompanyTemplate) bool { return t.ID == id })
	if i < 0 {
		return CompanyTemplate{}, false
	}
	template := companyTemplates[i]
	template.Roles = slices.Clone(template.Roles)
	return template, true
}

// UnmarshalJSON reads a role field by field: anything missing or of the
// wrong kind is empty, and checked decides what's kept.
func (r *Role) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	json.Unmarshal(data, &raw)
	text := func(key string) string {
		var s string
		json.Unmarshal(raw[key], &s)
		return s
	}
	*r = Role{ID: text("id"), Name: text("name"), Agent: text("agent"), Model: text("model"), Effort: text("effort"),
		Instructions: text("instructions"), Badge: text("badge"), Outfit: text("outfit")}
	// Missing from a role kept before roles asked questions; text among them is kept.
	var questions []json.RawMessage
	json.Unmarshal(raw["questions"], &questions)
	for _, question := range questions {
		var s string
		if json.Unmarshal(question, &s) == nil {
			r.Questions = append(r.Questions, s)
		}
	}
	// Missing from a role kept before roles had briefs; an unknown kind isn't one.
	var brief map[string]json.RawMessage
	if json.Unmarshal(raw["brief"], &brief) == nil {
		field := func(key string) string {
			var s string
			json.Unmarshal(brief[key], &s)
			return s
		}
		if kind := field("kind"); kind == "text" || kind == "library" || kind == "file" {
			r.Brief = &RoleBrief{Kind: kind, ID: field("id"), Text: field("text"), FileName: field("fileName")}
		}
	}
	return nil
}

// checkedBriefFile is a picked brief as kept, as the Mac app keeps it: its
// text without a byte-order mark, with plain line ends and no control
// characters but tabs, and its name without a folder; false if it's empty,
// too long, not text, or not a .md, .markdown or .txt file. Its
// placeholders are checked by the Mac app, which fills them.
func checkedBriefFile(text, name string) (RoleBrief, bool) {
	if strings.ContainsAny(text, "\x00\uFFFD") {
		return RoleBrief{}, false
	}
	text = strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(text, "\uFEFF"), "\r\n", "\n"), "\r", "\n")
	text = strings.Map(func(c rune) rune {
		if c != '\n' && c != '\t' && unicode.IsControl(c) {
			return -1
		}
		return c
	}, text)
	parts := strings.FieldsFunc(name, func(c rune) bool { return c == '/' || c == '\\' })
	fileName := ""
	if len(parts) > 0 {
		fileName = strings.TrimSpace(strings.Map(func(c rune) rune {
			if unicode.IsControl(c) {
				return -1
			}
			return c
		}, parts[len(parts)-1]))
	}
	extension := strings.ToLower(strings.TrimPrefix(filepath.Ext(fileName), "."))
	if strings.TrimSpace(text) == "" || len(text) > roleBriefFileLimit || fileName == "" || len([]rune(fileName)) > roleBriefFileNameLimit ||
		!slices.Contains([]string{"md", "markdown", "txt"}, extension) {
		return RoleBrief{}, false
	}
	return RoleBrief{Kind: "file", Text: text, FileName: fileName}, true
}

// defaultBrief is the brief a role kept without one is given, as the Mac
// app gives it: a shipped role still on its shipped instructions, its own
// from the library; any other, its instructions, so an edit of yours stays yours.
func (r Role) defaultBrief() *RoleBrief {
	library, ok := briefLibraryOfRole[r.ID]
	if !ok && slices.Contains(briefLibraryIDs, r.ID) {
		library, ok = r.ID, true
	}
	if ok && slices.ContainsFunc(shippedRoles, func(s Role) bool { return s.ID == r.ID && s.Instructions == r.Instructions }) {
		return &RoleBrief{Kind: "library", ID: library}
	}
	return &RoleBrief{Kind: "text", Text: r.Instructions}
}

// shippedWithBriefs are the shipped roles as setup is sent them, each with the
// brief it comes with, as the Mac's Role.jsonObject sends them: a role kept is
// given that brief (checkedRoles), so without it "Back to how it came" would
// take every shipped role for changed.
func shippedWithBriefs() []Role {
	roles := slices.Clone(shippedRoles)
	for i := range roles {
		if roles[i].Brief == nil {
			roles[i].Brief = roles[i].defaultBrief()
		}
	}
	return roles
}

// checked is the role as kept, and false without an id or a name. An
// unknown agent is Claude Code; a model with anything but a model name's
// characters, an effort the agent hasn't, an unknown badge or an outfit the
// office doesn't know is none.
func (r Role) checked() (Role, bool) {
	id := strings.TrimSpace(r.ID)
	// What a hire's words would show escaped (a line end, another control character, a line separator, a bidi
	// control) goes from a name, as a space: the GM can write roles too (FXPICKEDPROJECTR3, N1).
	name := strings.TrimSpace(strings.Join(strings.FieldsFunc(r.Name, escapedInWords), " "))
	name = strings.TrimSpace(string([]rune(name)[:min(len([]rune(name)), roleNameLimit)]))
	if len(id) < 1 || len(id) > 32 || strings.ContainsFunc(id, func(c rune) bool { return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') }) || name == "" {
		return Role{}, false
	}
	agent := Agent(r.Agent)
	// As any agent Smolcorp doesn't know, an ACP agent that isn't on the known list is read as Claude Code, which
	// the fence covers.
	if _, known := agent.acpKnown(); !slices.Contains(agents, agent) && !known {
		agent = Claude
	}
	model := strings.TrimSpace(r.Model)
	if len(model) > roleModelLimit || strings.ContainsFunc(model, func(c rune) bool {
		return !(c < unicode.MaxASCII && (unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune("-._/:[]", c)))
	}) {
		model = ""
	}
	effort := ""
	if agent.HasEffortDial() && slices.Contains(effortLevels, r.Effort) {
		effort = r.Effort
	}
	// Lines and tabs stay; other control characters go.
	instructions := strings.TrimSpace(strings.Map(func(c rune) rune {
		if c != '\n' && c != '\t' && unicode.IsControl(c) {
			return -1
		}
		return c
	}, r.Instructions))
	instructions = string([]rune(instructions)[:min(len([]rune(instructions)), roleInstructionsLimit)])
	badge := ""
	if slices.Contains(roleBadges, r.Badge) {
		badge = r.Badge
	}
	outfit := ""
	if r.Outfit != "auto" && slices.Contains(teamChoices["outfit"], r.Outfit) {
		outfit = r.Outfit
	}
	// Each question one line, without control characters; empty ones go.
	questions := []string{}
	for _, question := range r.Questions {
		question = strings.TrimSpace(strings.Map(func(c rune) rune {
			if unicode.IsControl(c) {
				return -1
			}
			return c
		}, question))
		question = strings.TrimSpace(string([]rune(question)[:min(len([]rune(question)), roleQuestionLimit)]))
		if question != "" && len(questions) < roleQuestionsMost {
			questions = append(questions, question)
		}
	}
	// A brief that can't be one is none. One on its own instructions has them as its text, or gives them its own.
	var brief *RoleBrief
	if r.Brief != nil {
		switch r.Brief.Kind {
		case "library":
			if slices.Contains(briefLibraryIDs, r.Brief.ID) {
				brief = &RoleBrief{Kind: "library", ID: r.Brief.ID}
			}
		case "file":
			if file, ok := checkedBriefFile(r.Brief.Text, r.Brief.FileName); ok {
				brief = &file
			}
		case "text":
			if instructions == "" {
				given, _ := Role{ID: id, Name: name, Instructions: r.Brief.Text}.checked()
				instructions = given.Instructions
			}
			brief = &RoleBrief{Kind: "text", Text: instructions}
		}
	}
	return Role{ID: id, Name: name, Agent: string(agent), Model: model, Effort: effort, Questions: questions, Instructions: instructions,
		Badge: badge, Outfit: outfit, Brief: brief}, true
}

// checkedRoles is roles as kept: each checked, each id once, and every one of
// your own, in their order. None is an empty list. A
// shipped role still as 1.7.1 had it is brought up to date, and one still as
// it was before it had an outfit gets it. Each has a brief: one kept without
// is given its defaultBrief.
func checkedRoles(roles []Role) []Role {
	kept := []Role{}
	for _, given := range roles {
		role, ok := given.checked()
		if !ok || slices.ContainsFunc(kept, func(r Role) bool { return r.ID == role.ID }) {
			continue
		}
		if role.Brief == nil && (slices.ContainsFunc(shippedIn171, role.sameAs) || slices.ContainsFunc(shippedBeforeOutfits(), role.sameAs)) {
			role = shippedRoles[slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == role.ID })]
		}
		// A role from before 1.26 sharpened it, on its own library brief or none: another brief is yours, and stays.
		if slices.ContainsFunc(shippedBefore126(), role.sameAs) && (role.Brief == nil || *role.Brief == RoleBrief{Kind: "library", ID: role.ID}) {
			role = shippedRoles[slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == role.ID })]
		}
		// The General Manager from before it ran a team, whatever brief it was kept with: sameAs leaves briefs aside.
		if slices.ContainsFunc(shippedBeforeTeams(), role.sameAs) {
			role = shippedRoles[slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == role.ID })]
		}
		if role.Brief == nil {
			role.Brief = role.defaultBrief()
		}
		kept = append(kept, role)
	}
	return kept
}

// syncedRoles is roles as setup sends them, with a brief on their own
// instructions kept the same text as those, as the Mac app keeps it:
// whichever of the two changed from saved wins, the brief's text if both did.
// A library role whose instructions changed is on them from then on, so an
// edit is never ignored.
func syncedRoles(given, saved []Role) []Role {
	synced := slices.Clone(given)
	for i, role := range synced {
		j := slices.IndexFunc(saved, func(s Role) bool { return s.ID == role.ID })
		if role.Brief != nil && role.Brief.Kind == "library" && j >= 0 && role.Instructions != saved[j].Instructions {
			synced[i].Brief = &RoleBrief{Kind: "text", Text: role.Instructions}
			continue
		}
		if role.Brief == nil || role.Brief.Kind != "text" {
			continue
		}
		before := role.Instructions
		if j >= 0 {
			before = saved[j].Instructions
		}
		if role.Brief.Text != "" && role.Brief.Text != before {
			synced[i].Instructions = role.Brief.Text
		}
		synced[i].Brief = &RoleBrief{Kind: "text", Text: synced[i].Instructions}
	}
	return synced
}

// sameAs is whether two roles are the same in every part but their briefs.
func (r Role) sameAs(other Role) bool {
	return r.ID == other.ID && r.Name == other.Name && r.Agent == other.Agent && r.Model == other.Model && r.Effort == other.Effort &&
		slices.Equal(r.Questions, other.Questions) && r.Instructions == other.Instructions && r.Badge == other.Badge &&
		r.Outfit == other.Outfit
}

// roleStart is how a role's agent came to start where it is.
type roleStart int

const (
	// From a terminal with `smolcorp run --role`, in the folder you started it in.
	startedHere roleStart = iota
	// Hired from the office at a desk pinned to a project, in that project.
	hiredAtPinnedDesk
	// Hired from the office into the folder set up for new hires, such as
	// ~/Projects, rather than a project.
	hiredIntoGeneralFolder
)

// pickedStart is the project the office picked for a hire before hiring it (hirepick.go: a Mac whose hires start in
// their sandbox): its name in the folder for hires, and the branch of the hire's own worktree of it ("" for a project
// that isn't a repo, which it works in itself). The zero value is none picked.
type pickedStart struct{ project, branch string }

// words are what a hire whose project was picked is told of where it starts, in place of the question which project
// to work on (FXPICKEDPROJECT): the project by its name, and its own worktree and branch, as a pinned desk's hire is
// told its desk's project. folder is as it is shown. A project that isn't a repo is the folder it starts in, so it is
// named once (FXPICKEDPROJECTR1, N1).
func (p pickedStart) words(folder string) string {
	if p.branch == "" {
		return "You've started in " + folder + ", the project you were hired for."
	}
	return "You've started in " + folder + ", your own worktree of " + shownInWords(p.project) + ", the project you were hired for, " +
		"on your own branch " + shownInWords(p.branch) + "."
}

// firstMessage is what the agent is first told: to only ask, in its first
// reply, which project to work on and the role's own questions, and to wait
// for the answers; then the role's instructions. Started where you chose,
// from a terminal, or at a pinned project's desk, it asks you to confirm
// that folder instead. A hire's words are the Mac app's.
func (r Role) firstMessage(folder string, how roleStart) string {
	return r.firstMessageIn(folder, how, pickedStart{})
}

// firstMessageIn is firstMessage for a hire whose project the office picked, when picked names one: it is told that
// project, its worktree and its branch, and asks only the role's own questions (none: it goes on to the role's
// instructions).
func (r Role) firstMessageIn(folder string, how roleStart, picked pickedStart) string {
	if homeDir != "" {
		if rest, err := filepath.Rel(homeDir, folder); err == nil && !strings.HasPrefix(rest, "..") {
			folder = filepath.Join("~", rest)
		}
	}
	folder = shownInWords(folder) // on one line, whatever its name (FXPICKEDPROJECTR1, B1)
	var asked []string
	if picked.project == "" {
		asked = append(asked, "1. "+map[roleStart]string{
			startedHere:            "You've started in " + folder + ". Is that the one to work on?",
			hiredAtPinnedDesk:      "You've started in " + folder + ", this desk's project. Is that the one to work on?",
			hiredIntoGeneralFolder: "Which project should you work on: a folder on this computer, or a GitHub repository?",
		}[how])
	}
	for _, question := range r.Questions {
		asked = append(asked, fmt.Sprintf("%d. %s", len(asked)+1, question))
	}
	then := "ask me what to do."
	if r.Instructions != "" {
		then = "as my " + r.Name + ": " + r.Instructions
	}
	told := ""
	if picked.project != "" {
		told = picked.words(folder) + " "
		if len(asked) == 0 {
			return told + strings.ToUpper(then[:1]) + then[1:]
		}
	} else if how == hiredIntoGeneralFolder {
		told = "You've started in " + folder + ", a general folder, not a project. "
	}
	return told + "Your first reply must only ask me the questions below, all together. Don't read code, run commands or start any " +
		"work until I've answered them.\n\n" + strings.Join(asked, "\n") + "\n\nOnce I've answered, " + then
}

// arguments are how the role's agent starts: its model, its effort, and
// message as its first. Each option is written whole, with its value after
// `=`, and the message after `--` where it stands alone, so text starting
// with a dash is never read as an option. Grok starts as it is: how it takes
// these hasn't been checked.
//
// An ACP agent (an Agent of the kind acpKind) starts as its entry in the known list says, and nothing more: its model
// and its first message don't go in its arguments, they are asked for through the protocol (session/new, then
// session/prompt). An ACP agent the list doesn't have starts with none.
func (r Role) arguments(message string) []string {
	if Agent(r.Agent).IsACP() {
		_, args, _ := Agent(r.Agent).acpLaunch()
		return args
	}
	var args []string
	if r.Model != "" && Agent(r.Agent) != Grok {
		args = append(args, "--model="+r.Model)
	}
	switch Agent(r.Agent) {
	case Claude:
		if r.Effort != "" {
			args = append(args, "--effort="+r.Effort)
		}
		return append(args, "--", message)
	case Codex:
		return append(args, "--", message)
	case Gemini:
		return append(args, "--prompt-interactive="+message)
	case OpenCode:
		return append(args, "--prompt="+message)
	}
	return nil
}

// resumeArguments are a Claude Code role's arguments to go on with session: its model and effort, then --resume, with
// --fork-session to start a session of its own from it, and message, when there is one, after `--` as a fresh start's.
func (r Role) resumeArguments(session string, fork bool, message string) []string {
	var args []string
	if r.Model != "" {
		args = append(args, "--model="+r.Model)
	}
	if r.Effort != "" {
		args = append(args, "--effort="+r.Effort)
	}
	args = append(args, "--resume", session)
	if fork {
		args = append(args, "--fork-session")
	}
	if message != "" {
		args = append(args, "--", message)
	}
	return args
}

// roleAgents are the agents a role can be, for the setup page: whether each
// has an effort, whether it takes a first message, and notOnMac: why its hires
// can't start here yet (a Mac's Codex, Gemini CLI, OpenCode and Grok while the
// sandbox is in force, notonamac.go), which the role editor and the hire sheet
// show, or "". Every system sends it, so setup's answer has one shape
// everywhere (the route contract's known gap).
func roleAgents(sandboxInForce bool) []map[string]any {
	list := []map[string]any{}
	for _, agent := range agents {
		list = append(list, map[string]any{"id": agent, "name": agent.Name(), "effort": agent.HasEffortDial(), "starts": agent != Grok,
			"notOnMac": notOnAMacYet(agent, sandboxInForce)})
	}
	return list
}

// forPhone is what the phone is told of a role: never its instructions.
func (r Role) forPhone() map[string]any {
	return map[string]any{"id": r.ID, "name": r.Name, "badge": r.Badge, "outfit": r.Outfit}
}
