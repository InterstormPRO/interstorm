// French translations for the knowledge-base / RAG UI added in phase 4.5.
module.exports = {
	navKnowledge: "Bases de connaissances",
	toastKnowledgeBase: "Base de connaissances",
	tabKnowledge: "Connaissances",
	knowledge: {
		title: "Bases de connaissances",
		description:
			"Une bibliothèque de l'espace de travail partagée par les agents qui y sont rattachés. Importez les documents ici, puis choisissez dans les réglages d'un agent les bases qu'il peut interroger — un agent ne lit que les bases auxquelles il est rattaché.",
		newBase: "Nouvelle base",
		disabled:
			"Cette installation n'a pas de base de données de connaissances configurée : rien ne peut encore être enregistré.",
		loading: "Chargement des bases de connaissances…",
		loadFailed: "Impossible de charger les bases de connaissances.",
		empty: {
			title: "Aucune base de connaissances",
			description:
				"Créez une base et importez les documents à partir desquels les agents doivent répondre.",
		},
		counts_one: "{{count}} document · {{chunks}} fragments",
		counts_many: "{{count}} de documents · {{chunks}} fragments",
		counts_other: "{{count}} documents · {{chunks}} fragments",
		chunking:
			"Fragments de {{size}} jetons, avec {{overlap}} jetons de recouvrement.",
		chunkingNote:
			"S'applique aux documents importés à partir de maintenant. Retraitez un document existant pour lui appliquer les nouveaux réglages.",
		edit: "Modifier la base",
		delete: "Supprimer la base",
		deleteDialog: {
			title: "Supprimer la base de connaissances ?",
			description_one:
				"« {{name}} » et son {{count}} document seront supprimés, et tous les agents rattachés perdront l'accès. Cette action est irréversible.",
			description_many:
				"« {{name}} » et ses {{count}} de documents seront supprimés, et tous les agents rattachés perdront l'accès. Cette action est irréversible.",
			description_other:
				"« {{name}} » et ses {{count}} documents seront supprimés, et tous les agents rattachés perdront l'accès. Cette action est irréversible.",
			cancel: "Annuler",
			deleting: "Suppression…",
			confirm: "Supprimer la base",
			error: "Impossible de supprimer la base de connaissances.",
		},
		formDialog: {
			createTitle: "Nouvelle base de connaissances",
			createDescription:
				"Un dossier pour les documents que les agents interrogent. Son découpage en fragments s'applique à tous les documents qui y sont importés.",
			editTitle: "Modifier la base de connaissances",
			editDescription:
				"Renommez la base, décrivez son contenu ou changez la façon dont les nouveaux documents sont découpés.",
			nameLabel: "Nom",
			namePlaceholder: "Manuel d'ingénierie",
			descriptionLabel: "Description",
			descriptionPlaceholder:
				"Que couvre cette base, et pour quelles tâches un agent doit-il l'utiliser ?",
			chunkSizeLabel: "Taille des fragments",
			chunkSizeHint: "Jetons par fragment, {{min}}–{{max}}.",
			chunkOverlapLabel: "Recouvrement des fragments",
			chunkOverlapHint:
				"Jetons partagés par des fragments voisins ; inférieur à la taille des fragments.",
			cancel: "Annuler",
			save: "Enregistrer",
			saving: "Enregistrement…",
			create: "Créer la base",
			nameTaken: "Une base de connaissances porte déjà ce nom.",
			invalidName: "Un nom est requis, 200 caractères au maximum.",
			invalidChunking:
				"La taille des fragments doit être comprise entre {{min}} et {{max}} jetons et le recouvrement doit être inférieur.",
			notFound: "Cette base de connaissances n'existe plus.",
			generic: "Impossible d'enregistrer la base de connaissances.",
		},
		documents: {
			title: "Documents",
			description:
				"PDF, Word (.docx), HTML, Markdown, texte brut, CSV ou JSON — 20 Mo maximum chacun.",
			upload: "Importer des documents",
			uploading: "Importation…",
			dropHint: "Déposez les fichiers ici ou sélectionnez-les",
			duplicate:
				"« {{name}} » est déjà dans cette base : rien n'a été importé deux fois.",
			uploadFailed: "Impossible d'importer « {{name}} » : {{reason}}",
			uploadFailedGeneric: "l'importation a échoué.",
			uploadTooLarge: "le fichier dépasse 20 Mo.",
			uploadUnsupported: "ce type de fichier ne peut pas être lu.",
			uploadEmpty: "le fichier ne contient aucun texte à indexer.",
			loading: "Chargement des documents…",
			loadFailed: "Impossible de charger les documents.",
			empty: {
				title: "Aucun document",
				description:
					"Importez un fichier : il devient interrogeable en quelques secondes.",
			},
			columns: {
				name: "Document",
				status: "État",
				chunks: "Fragments",
				actions: "Actions",
			},
			status: {
				pending: "En attente",
				processing: "Traitement",
				ready: "Prêt",
				failed: "Échec",
			},
			reprocess: "Retraiter",
			reprocessError:
				"Impossible de mettre le document en file d'attente pour un nouveau traitement.",
			delete: "Supprimer le document",
			deleteDialog: {
				title: "Supprimer le document ?",
				description_one:
					"« {{name}} » et son {{count}} fragment seront retirés de cette base.",
				description_many:
					"« {{name}} » et ses {{count}} de fragments seront retirés de cette base.",
				description_other:
					"« {{name}} » et ses {{count}} fragments seront retirés de cette base.",
				cancel: "Annuler",
				deleting: "Suppression…",
				confirm: "Supprimer",
				error: "Impossible de supprimer le document.",
			},
		},
	},
	agentKnowledge: {
		title: "Connaissances et données",
		description:
			"Les bases de connaissances que cet agent peut interroger. Une base contient des documents importés que Paca découpe en fragments et retrouve par le sens.",
		manage: "Gérer les bases de connaissances",
		loading: "Chargement des bases de connaissances…",
		loadFailed:
			"Impossible de charger les bases de connaissances. Veuillez réessayer.",
		empty: {
			title: "Aucune base de connaissances",
			description:
				"Un administrateur de l'espace de travail importe des documents dans Réglages → Bases de connaissances. Dès qu'une base existe, vous pouvez la rattacher ici.",
		},
		counts_one: "{{count}} document · {{chunks}} fragments",
		counts_many: "{{count}} de documents · {{chunks}} fragments",
		counts_other: "{{count}} documents · {{chunks}} fragments",
		bindingNote:
			"Un agent n'interroge que les bases auxquelles il est rattaché. En mode automatique, Paca ajoute au prompt les fragments les plus pertinents ; l'agent peut aussi les rechercher lui-même avec son outil rag_search.",
		saveFailed: "Impossible d'enregistrer le rattachement. Veuillez réessayer.",
	},
	threadSources: {
		title_one: "Source ({{count}})",
		title_many: "Sources ({{count}})",
		title_other: "Sources ({{count}})",
		citation: "Source {{index}}",
		preview: "Aperçu de {{name}}",
		previewDescription: "{{kb}} · fragment {{chunk}}",
		score: "Pertinence {{percent}} %",
		openOriginal: "Ouvrir l'original",
		close: "Fermer",
	},
};
