// GamesManage game management
export default {
  'pages.gamesManage.title': 'Games',
  'pages.gamesManage.page.subTitle':
    'Create, edit and delete game entities; environments are managed on the Game Environments page.',
  'pages.gamesManage.action.create': 'Add Game',
  'pages.gamesManage.action.edit': 'Edit',
  'pages.gamesManage.action.delete': 'Delete',
  'pages.gamesManage.column.name': 'Game Key',
  'pages.gamesManage.column.aliasName': 'Display Name',
  'pages.gamesManage.column.icon': 'Icon',
  'pages.gamesManage.column.envs': 'Envs',
  'pages.gamesManage.column.status': 'Status',
  'pages.gamesManage.column.actions': 'Actions',
  'pages.gamesManage.create.subTitle':
    'You can continue editing the display name and icon on the list page after creation.',
  'pages.gamesManage.create.success': 'Game created',
  'pages.gamesManage.delete.title': 'Delete Game',
  'pages.gamesManage.delete.confirm': 'Delete game "{name}"?',
  'pages.gamesManage.delete.success': 'Game deleted',
  'pages.gamesManage.delete.blockedByEnvs':
    'Delete all environments of this game before deleting the game.',
  'pages.gamesManage.edit.subTitle':
    'Edit the display name and icon; clearing the icon restores the default dice icon.',
  'pages.gamesManage.edit.success': 'Game updated',
  'pages.gamesManage.edit.notFound': 'Game not found',
  'pages.gamesManage.edit.notFoundDesc':
    'This game may have been deleted. Return to the list and refresh.',
  'pages.gamesManage.form.name': 'Game Key (Name)',
  'pages.gamesManage.form.nameExtra':
    'Used as the business identifier after creation; cannot be changed.',
  'pages.gamesManage.form.nameRequired': 'Enter a game key (letters, digits, _ - @)',
  'pages.gamesManage.form.namePattern': 'Only letters, digits, _ - @',
  'pages.gamesManage.form.gameId': 'Game ID (gameId)',
  'pages.gamesManage.form.gameIdPattern': 'Only letters, digits, _ - (lowercased on submit)',
  'pages.gamesManage.form.gameIdExtra':
    'Business identifier aligned with the SDK-registered gameId (hyphens allowed); derived from the key when empty, where hyphens normalize to underscores.',
  'pages.gamesManage.form.aliasName': 'Display Name',
  'pages.gamesManage.form.aliasNameExtra':
    'Used across the console; defaults to the game key when empty.',
  'pages.gamesManage.form.aliasNameRequired': 'Display name cannot be empty',
  'pages.gamesManage.form.description': 'Description',
  'pages.gamesManage.form.icon': 'Icon',
  'pages.gamesManage.form.iconExtra':
    'Upload a file or enter an image URL; shows the default dice icon when unset.',
  'pages.gamesManage.form.save': 'Save',
  'pages.gamesManage.form.submit': 'Create',
};
