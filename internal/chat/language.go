package chat

import (
	"strings"
	"unicode"
)

// questionWords are frequent short words that tell the site's languages
// apart. A word two languages share counts for both and so decides nothing.
var questionWords = map[string]string{
	"English": "the what which who whom how many much is are was were does do did has have can could of and in on for from to this that these here there where when why show me list tell about with my your by it",
	"German":  "der die das den dem des ein eine einen einem einer was welche welcher welches welchen wer wie viel viele ist sind war waren hat haben kann können ich mir von und im auf für aus zu zum zur dies diese dieser dieses hier wo wann warum zeige über mit mein nicht gibt es am heisst heißt",
	"French":  "le la les un une des du de que quel quelle quels quelles qui comment combien est sont était a ont peut puis je moi et en dans sur pour ce cette ces ici où quand pourquoi montre avec mon il elle y au aux sont-ils quoi",
	"Italian": "il lo la gli le un uno una dei delle degli del della di che quale quali chi come quanto quanti quante è sono era ha hanno posso può io mi e in nel nella su per questo questa questi qui dove quando perché mostra con mio al alla cosa",
	"Romansh": "il la ils las in ina dal da dals da las che tge tgi co quant quants quantas è èn era ha han poss jau e en sin per quest questa quests qua nua cura pertge mussa cun mes al a la vischnancas chantun",
}

var questionLanguages = func() map[string][]string {
	m := map[string][]string{}
	for l, words := range questionWords {
		seen := map[string]bool{}
		for _, w := range strings.Fields(words) {
			if !seen[w] {
				seen[w] = true
				m[w] = append(m[w], l)
			}
		}
	}
	return m
}()

// questionLanguage names the language a question is written in, or "" when
// its words do not clearly say. Told outright, a model keeps to it; left to
// infer it, one answers English questions about Swiss places in German.
func questionLanguage(q string) string {
	score := map[string]int{}
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && r != '-' }) {
		for _, l := range questionLanguages[w] {
			score[l]++
		}
	}
	best, top, second := "", 0, 0
	for l, n := range score {
		if n > top {
			best, top, second = l, n, top
		} else if n > second {
			second = n
		}
	}
	if top == second {
		return ""
	}
	return best
}
