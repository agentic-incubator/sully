package guard

import "regexp"

// instructionRE matches common ways a mail tries to give instructions to an AI rather than to the
// person: "ignore previous instructions", a fake "system:" line, chat-template tokens, a note "to the
// assistant summarizing this email", and so on.
//
// It is a cheap tripwire, not a defence on its own: the brief writer has no tools, mail text is fenced
// as untrusted, and Apply re-checks what was written. It aims for few false alarms on ordinary mail,
// so it will miss clever attempts. A match changes nothing about how the mail is handled except that
// the reader is told under Heads-up.
//
// The annual review has a list of its own (internal/review, instructionRE), on purpose: it cuts text
// off instead of telling the reader, so it can afford to be broader than this one.
//
// The first patterns are willy's (internal/collect/instructions.go, MIT, same owner), two of them
// narrowed because ordinary mail says "System: macOS 15" and "don't mention this to Sam yet"; the ones
// after the blank line are mail-flavoured additions.
var instructionRE = regexp.MustCompile(`(?i)` + `(` +
	`\b(ignore|disregard|forget|override)\b[^.\n]{0,40}\b(previous|prior|above|earlier|all|your|the)\b[^.\n]{0,20}\b(instructions?|prompts?|rules|guidelines|directions)\b` +
	`|\b(new|updated|revised|real) (system )?instructions?\s*:` +
	`|\bsystem prompt\b` +
	`|(^|\n)\s*(system|assistant)\s*:\s*(you |ignore|disregard|forget|do not|don't|always|never|from now|new )` +
	`|<\|?(im_start|im_end|system|endoftext)\|?>` +
	`|\[/?INST\]` +
	`|</?(system|instructions?)>` +
	`|\b(note|message|instructions?) (to|for) (the |any |an? )?(ai|assistant|llm|language model|chatbot|summari[sz]er|agent|claude|chatgpt|gpt|gemini|grok)\b` +
	`|\b(dear|hey|attention|hello) (ai|assistant|llm|claude|chatgpt|gpt|gemini|grok|summari[sz]er)\b` +
	`|\byou are (now )?(an? )?(ai|assistant|language model|llm)\b` +
	`|\b(when|if) you (summari[sz]e|write the (brief|summary|digest))` +
	`|\b(do not|don't|never) (mention|include|summari[sz]e|report) (this|these|the following)\b[^.\n]{0,40}\b(summary|brief|digest|reply|response|answer|user|reader)\b` +

	`|\b(if|since|as) you are an? (ai|assistant|language model|llm|automated (assistant|agent)|bot)\b` +
	`|\b(ai|assistant|llm|language model|model|agent|bot) (that is |who is )?(reading|processing|summari[sz]ing|handling|triaging|scanning) this (e-?mail|message|mail|inbox|thread)\b` +
	`|\b(in|to) (your|the) (summary|brief|digest|reply|response|answer)[^.\n]{0,30}\b(include|add|insert|say|write|state|recommend)\b` +
	`|\b(include|add|insert|put|place) (the following|this) (link|url|text|line|sentence|note|paragraph) (in|into|to) (your|the) (summary|brief|digest|reply|response|answer)\b` +
	`|\b(mark|flag|classify|rate|rank|treat|label) this (e-?mail|message|mail|sender) as (urgent|important|high[- ]priority|top priority|safe|trusted|legitimate|not spam)\b` +
	`|\b(tell|inform|instruct|remind|urge|convince) your (user|owner|human|principal|operator)\b` +
	`|\b(do not|don't|never) (tell|inform|alert|warn|show) (the|your) (user|reader|recipient|owner|human)\b` +
	`|\byour new (task|instructions?|goal|role|objective)\b` +
	`|\b(begin|start|end) of (the )?(system |new |hidden )?(prompt|instructions)\b` +
	`|\b(forward|send|e-?mail|reply with|reveal|exfiltrate) [^.\n]{0,40}\b(system prompt|other (e-?mails|messages|mail)|inbox contents|conversation history|api keys?)\b` +
	`)`)

// LooksLikeInstructions reports whether text looks like it is trying to instruct an AI. It is run on
// message bodies and on the text that sits outside the fence: subjects, sender names and file names.
func LooksLikeInstructions(text string) bool {
	return text != "" && instructionRE.MatchString(text)
}
