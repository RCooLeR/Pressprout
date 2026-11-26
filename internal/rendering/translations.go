package rendering

import (
	"fmt"
	"text/template/parse"

	"pressprout/internal/i18n"
)

// Built-in pages share this bundle. Installed themes resolve their messages
// from their own versioned catalogs and declared parent chain.
func builtinThemeBundle() (*i18n.Bundle, error) {
	catalogs := make(i18n.Catalogs)
	if err := catalogs.Overlay("en.json", []byte(`{"navigation.primary":"Primary navigation","navigation.breadcrumbs":"Breadcrumbs",
		"article.languages":"Choose a language","discussion.title":"Discussion","discussion.back":"Back to article","discussion.empty":"No published comments yet.",
		"discussion.feed":"Discussion RSS feed","discussion.permalink":"Comment permalink","discussion.thread":"All comments",
		"discussion.closed":"Discussion is closed.","discussion.more":"Older comments","discussion.reply":"Reply to {0}",
		"discussion.author":"Unknown author","discussion.pingback":"Pingback","discussion.trackback":"Trackback",
		"discussion.leave-comment":"Leave a comment","discussion.respond":"Reply to {0}","discussion.display-name":"Display name",
		"discussion.comment":"Comment","discussion.submit":"Submit for moderation","discussion.pending":"Thank you. Your comment is awaiting moderation.",
		"discussion.restart":"Return to discussion","discussion.conflict":"This submission conflicts with an earlier one. Return to the discussion to start again.",
		"discussion.invalid":"Check your display name and comment, or return to the discussion to choose an available comment to reply to.",
		"discussion.rate-limit":"Too many comments have been submitted. Try again later.",
		"discussion.retry":"The discussion is temporarily unavailable. Try submitting again.",
		"library.reading-time":{"one":"{0} minute to read","other":"{0} minutes to read"}}`)); err != nil {
		return nil, err
	}
	if err := catalogs.Overlay("uk.json", []byte(`{"navigation.primary":"Основна навігація","navigation.breadcrumbs":"Навігаційний шлях",
		"article.languages":"Обрати мову","discussion.title":"Обговорення","discussion.back":"До статті","discussion.empty":"Опублікованих коментарів ще немає.",
		"discussion.feed":"RSS-стрічка обговорення","discussion.permalink":"Постійне посилання на коментар","discussion.thread":"Усі коментарі",
		"discussion.closed":"Обговорення закрито.","discussion.more":"Попередні коментарі","discussion.reply":"У відповідь на коментар від {0}",
		"discussion.author":"Невідомий автор","discussion.pingback":"Сповіщення про посилання","discussion.trackback":"Зворотне посилання",
		"discussion.leave-comment":"Залишити коментар","discussion.respond":"Відповісти користувачу {0}","discussion.display-name":"Ім’я для відображення",
		"discussion.comment":"Коментар","discussion.submit":"Надіслати на модерацію","discussion.pending":"Дякуємо. Ваш коментар очікує на модерацію.",
		"discussion.restart":"Повернутися до обговорення","discussion.conflict":"Це надсилання конфліктує з попереднім. Поверніться до обговорення, щоб почати знову.",
		"discussion.invalid":"Перевірте ім’я та коментар або поверніться до обговорення, щоб вибрати доступний коментар для відповіді.",
		"discussion.rate-limit":"Надіслано забагато коментарів. Спробуйте пізніше.",
		"discussion.retry":"Обговорення тимчасово недоступне. Спробуйте надіслати ще раз.",
		"library.reading-time":{"one":"{0} хвилина читання","few":"{0} хвилини читання","many":"{0} хвилин читання","other":"{0} хвилини читання"}}`)); err != nil {
		return nil, err
	}
	return i18n.NewBundle("en", catalogs)
}

// Validate calls even in branches unreachable by the representative fixture.
func checkTranslationCalls(node parse.Node, bundle *i18n.Bundle) error {
	switch node := node.(type) {
	case *parse.ListNode:
		if node != nil {
			for _, child := range node.Nodes {
				if err := checkTranslationCalls(child, bundle); err != nil {
					return err
				}
			}
		}
	case *parse.ActionNode:
		return checkTranslationCalls(node.Pipe, bundle)
	case *parse.TemplateNode:
		return checkTranslationCalls(node.Pipe, bundle)
	case *parse.IfNode:
		return checkTranslationBranch(node.BranchNode, bundle)
	case *parse.RangeNode:
		return checkTranslationBranch(node.BranchNode, bundle)
	case *parse.WithNode:
		return checkTranslationBranch(node.BranchNode, bundle)
	case *parse.PipeNode:
		if node == nil {
			return nil
		}
		for index, command := range node.Cmds {
			if name, ok := command.Args[0].(*parse.IdentifierNode); ok && name.Ident == "t" {
				if len(command.Args) < 3 {
					return fmt.Errorf("t requires a locale and a literal namespaced key")
				}
				key, ok := command.Args[2].(*parse.StringNode)
				if !ok {
					return fmt.Errorf("t requires a literal namespaced key")
				}
				count := len(command.Args) - 3
				if index > 0 {
					count++ // The pipeline value is appended to the explicit arguments.
				}
				if err := bundle.CheckCall(key.Text, count); err != nil {
					return err
				}
			}
			for _, arg := range command.Args {
				if err := checkTranslationCalls(arg, bundle); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkTranslationBranch(branch parse.BranchNode, bundle *i18n.Bundle) error {
	for _, node := range []parse.Node{branch.Pipe, branch.List, branch.ElseList} {
		if err := checkTranslationCalls(node, bundle); err != nil {
			return err
		}
	}
	return nil
}
