// component.pageRenderer.* - Operation/Task/Report renderers and templates
export default {
  'component.pageRenderer.activityConfig.pageSubtitle':
    'Business template · Activity list / Config versions / Publish / Rollback',
  'component.pageRenderer.activityConfig.pageTitle': 'Activity Config',
  'component.pageRenderer.banManagement.pageSubtitle':
    'Business template · Ban list / Unban / Extend / Batch unban',
  'component.pageRenderer.banManagement.pageTitle': 'Ban Management',
  'component.pageRenderer.composite.cascadePaused':
    'Section "{upstream}" failed; cascade to "{section}" is paused',
  'component.pageRenderer.composite.confirmDangerTitle': 'Confirm "{label}"',
  'component.pageRenderer.composite.confirmExecute': 'Confirm',
  'component.pageRenderer.composite.executeButton': 'Run',
  'component.pageRenderer.composite.executeFailed': 'Execution failed',
  'component.pageRenderer.composite.executeReplayed':
    '{title} was already submitted earlier; this response returns the server-recorded result (not re-executed)',
  'component.pageRenderer.composite.executeSuccess': '{title} completed successfully',
  'component.pageRenderer.composite.goToApprovals': 'Go to approvals',
  'component.pageRenderer.composite.goToTaskCenter': 'Go to task center',
  'component.pageRenderer.operationPage.button.goToTaskCenter': 'Go to task center',
  'component.pageRenderer.composite.rowActionsColumn': 'Actions',
  'component.pageRenderer.composite.selection.clear': 'Clear selection',
  'component.pageRenderer.composite.selection.count': 'Selected {count} item(s)',
  'component.pageRenderer.composite.selection.stale':
    'Filters changed; selected items are not in the current result set. Review, then clear or re-select.',
  'component.pageRenderer.composite.selection.targetList': 'View target list',
  'component.pageRenderer.composite.selection.targetListTitle':
    'Selected target list ({count} item(s))',
  'component.pageRenderer.composite.selection.visible': '{count} visible on this page',
  'component.pageRenderer.composite.tabFallback': 'Tab {n}',
  'component.pageRenderer.executorUnbound.description':
    'The function behind this page comes from uploaded material and has no runtime executor bound yet; execution is blocked. Bind it first.',
  'component.pageRenderer.executorUnbound.goBind': 'Go bind',
  'component.pageRenderer.executorUnbound.title': 'Executor not bound',
  'component.pageRenderer.executorUnbound.toast':
    'The function has no runtime executor bound yet; complete the binding first',
  'component.pageRenderer.expression.error.arrayIndexUnterminated': 'Array index is missing ]',
  'component.pageRenderer.expression.error.empty': 'Expression is empty',
  'component.pageRenderer.expression.error.illegalCharacter': 'Invalid character "{char}"',
  'component.pageRenderer.expression.error.illegalIndex': 'Invalid array index "{index}"',
  'component.pageRenderer.expression.error.illegalSegment': 'Invalid path segment "{segment}"',
  'component.pageRenderer.expression.error.notExpression':
    "Not an expression (should start with '{{' and end with '}}')",
  'component.pageRenderer.expression.error.unknownVariable': 'Unknown variable: {variable}',
  'component.pageRenderer.mailCompensation.pageSubtitle':
    'Business template · Task list / Target snapshot / Approval / Failure retry',
  'component.pageRenderer.mailCompensation.pageTitle': 'Mail & Compensation',
  'component.pageRenderer.operationPage.approval.incompleteDescription':
    'This returns an approvalId only and does not indicate a successful business execution.',
  'component.pageRenderer.operationPage.approval.incompleteTitle': 'Operation not completed yet',
  'component.pageRenderer.operationPage.approval.pendingSubtitle':
    'Execution continues after the approval is granted. Check the status in the Approval Center.',
  'component.pageRenderer.operationPage.approval.pendingTitle': 'Waiting for approval',
  'component.pageRenderer.operationPage.approval.queryFailed': 'Failed to query approval status',
  'component.pageRenderer.operationPage.approval.resultViewMissing':
    'Result view for post-approval execution is not configured',
  'component.pageRenderer.operationPage.approval.statusLabel': 'Approval status: {status}',
  'component.pageRenderer.operationPage.approval.taskStarted': 'Approval granted, task started',
  'component.pageRenderer.operationPage.button.goToApprovals': 'Go to approvals',
  'component.pageRenderer.operationPage.button.goToTasks': 'Go to task center',
  'component.pageRenderer.operationPage.button.queryTaskStatus': 'Query execution status',
  'component.pageRenderer.operationPage.button.refreshApproval': 'Refresh approval status',
  'component.pageRenderer.operationPage.button.resetResult': 'Reset result',
  'component.pageRenderer.operationPage.confirm.cancel': 'Cancel',
  'component.pageRenderer.operationPage.confirm.ok': 'OK',
  'component.pageRenderer.operationPage.confirm.title': 'Confirm operation',
  'component.pageRenderer.operationPage.error.missingBinding': 'No operation binding configured',
  'component.pageRenderer.operationPage.form.title': 'Run operation',
  'component.pageRenderer.operationPage.message.failed': 'Operation failed',
  'component.pageRenderer.operationPage.message.replayed':
    'The operation was already submitted earlier; this response returns the server-recorded result (not re-executed)',
  'component.pageRenderer.operationPage.message.submittedApproval':
    'Operation submitted for approval',
  'component.pageRenderer.operationPage.message.success': 'Operation succeeded',
  'component.pageRenderer.operationPage.message.taskSubmitted': 'Task submitted',
  'component.pageRenderer.operationPage.preview.blocked':
    'Operations are not executed in preview mode',
  'component.pageRenderer.operationPage.result.title': 'Execution result',
  'component.pageRenderer.operationPage.result.viewMissing': 'Result view is not configured',
  'component.pageRenderer.operationPage.stage.approval': 'Approval',
  'component.pageRenderer.operationPage.stage.execute': 'Execution',
  'component.pageRenderer.operationPage.stage.submit': 'Submit',
  'component.pageRenderer.operationPage.task.queryFailed': 'Failed to query task status',
  'component.pageRenderer.operationPage.task.runningSubtitle':
    'The async task is still running. Check its progress in the Task Center or on the task page.',
  'component.pageRenderer.orderReview.pageSubtitle':
    'Business template · Order query / Credit check / Reconciliation / Re-credit',
  'component.pageRenderer.orderReview.pageTitle': 'Order Review',
  'component.pageRenderer.playerManage.pageSubtitle':
    'CRUD template · List / Detail / Ban / Recharge / Mail',
  'component.pageRenderer.playerManage.pageTitle': 'Player Management',
  'component.pageRenderer.reportPage.button.clear': 'Clear',
  'component.pageRenderer.reportPage.button.clearResults': 'Clear results',
  'component.pageRenderer.reportPage.chart.empty': 'No data',
  'component.pageRenderer.reportPage.data.title': 'Data view',
  'component.pageRenderer.reportPage.empty.queryFirst': 'Query data first',
  'component.pageRenderer.reportPage.error.datasetMissed':
    'Report query result missed the dataset mapping',
  'component.pageRenderer.reportPage.error.missingBinding': 'No report binding configured',
  'component.pageRenderer.reportPage.error.queryFailed': 'Query failed: {detail}',
  'component.pageRenderer.reportPage.error.unknown': 'Unknown error',
  'component.pageRenderer.reportPage.export.csv': 'Export CSV',
  'component.pageRenderer.reportPage.export.csvOnly': 'Only CSV export is supported on this page',
  'component.pageRenderer.reportPage.export.excel': 'Export Excel',
  'component.pageRenderer.reportPage.export.failed': 'Export failed: {detail}',
  'component.pageRenderer.reportPage.export.noData': 'No data to export',
  'component.pageRenderer.reportPage.export.success': 'Export succeeded',
  'component.pageRenderer.reportPage.form.title': 'Report query',
  'component.pageRenderer.reportPage.message.querySuccess': 'Query succeeded',
  'component.pageRenderer.reportPage.pagination.total': '{total} items in total',
  'component.pageRenderer.reportPage.preview.blocked':
    'Report queries are not executed in preview mode',
  'component.pageRenderer.reportPage.preview.exportBlocked':
    'Data export is disabled in preview mode',
  'component.pageRenderer.reportPage.tab.chart': 'Chart',
  'component.pageRenderer.reportPage.tab.table': 'Table',
  'component.pageRenderer.reportPage.warning.bindingSubtitle':
    'ReportPage must map function results to pageState.dataset via an output selector.',
  'component.pageRenderer.reportPage.warning.bindingTitle': 'Report binding incomplete',
  'component.pageRenderer.reportPage.warning.semanticsSubtitle':
    'dataset.dimensions and dataset.metrics must be configured before publishing a ReportPage, otherwise no runnable chart or table can be generated.',
  'component.pageRenderer.reportPage.warning.semanticsTitle': 'Report semantics incomplete',
  'component.pageRenderer.resultView.booleanFalse': 'No',
  'component.pageRenderer.resultView.booleanTrue': 'Yes',
  'component.pageRenderer.fieldSemantic.unknownEnumValue': 'Unknown ({value})',
  'component.pageRenderer.fieldSemantic.invalidDateTime': 'Invalid datetime ({value})',
  'component.pageRenderer.resultView.emptyObject': 'Empty object',
  'component.pageRenderer.resultView.emptyTitleFallback': 'Result view not configured',
  'component.pageRenderer.resultView.fieldsMissingDescription':
    'PageSpec.resultView.fields declares no display fields; the operations console will not present raw JSON as a formal interface.',
  'component.pageRenderer.resultView.noStructuredResult':
    'Execution completed with no structured result',
  'component.pageRenderer.resultView.objectTag': 'Object',
  'component.pageRenderer.resultView.structureMismatchDescription':
    'ResultViewSpec.fields can only display object fields; adjust the result view in Page Studio.',
  'component.pageRenderer.resultView.structureMismatchTitle':
    'Result structure does not match ResultViewSpec',
  'component.pageRenderer.resultView.summaryArrayCount': 'Array of {count} items',
  'component.pageRenderer.resultView.titleFallback': 'Result',
  'component.pageRenderer.shell.configErrorTitle': 'Configuration error',
  'component.pageRenderer.shell.missingComposite':
    'Composite page is missing composite configuration',
  'component.pageRenderer.shell.missingOperation':
    'Operation page is missing operation configuration',
  'component.pageRenderer.shell.missingReport': 'Report page is missing report configuration',
  'component.pageRenderer.shell.missingResource': 'Resource page is missing resource configuration',
  'component.pageRenderer.shell.missingTask': 'Task page is missing task configuration',
  'component.pageRenderer.shell.unknownType': 'Unknown page type',
  'component.pageRenderer.shell.unsupportedType': 'Unsupported page type: {type}',
  'component.pageRenderer.taskPage.approval.completed': 'Approval granted, execution completed',
  'component.pageRenderer.taskPage.approval.pending': 'Waiting for approval',
  'component.pageRenderer.taskPage.approval.queryFailed': 'Failed to query approval status',
  'component.pageRenderer.taskPage.approval.statusLabel': 'Approval status: {status}',
  'component.pageRenderer.taskPage.approval.submitted':
    'Task submitted for approval; it starts after the approval is granted',
  'component.pageRenderer.taskPage.approval.submittedToast': 'Task submitted for approval',
  'component.pageRenderer.taskPage.approval.taskStarted': 'Approval granted, task started',
  'component.pageRenderer.taskPage.button.cancel': 'Cancel',
  'component.pageRenderer.taskPage.button.goToApprovals': 'Go to approvals',
  'component.pageRenderer.taskPage.button.goToTasks': 'Go to task center',
  'component.pageRenderer.taskPage.button.refresh': 'Refresh',
  'component.pageRenderer.taskPage.button.refreshApproval': 'Refresh approval status',
  'component.pageRenderer.taskPage.error.cancelFailed': 'Failed to cancel task: {detail}',
  'component.pageRenderer.taskPage.error.missingBinding': 'No task binding configured',
  'component.pageRenderer.taskPage.error.statusBindingUnmapped':
    'Task status binding is not mapped to pageState.taskStatus',
  'component.pageRenderer.taskPage.error.submitFailed': 'Task submission failed: {detail}',
  'component.pageRenderer.taskPage.error.submitFailedWithReason':
    'Task submission failed: {detail}{reason}',
  'component.pageRenderer.taskPage.error.unknown': 'Unknown error',
  'component.pageRenderer.taskPage.events.title': 'Task events',
  'component.pageRenderer.taskPage.form.title': 'Submit task',
  'component.pageRenderer.taskPage.message.cancelled': 'Task cancelled',
  'component.pageRenderer.taskPage.message.submitted': 'Task submitted',
  'component.pageRenderer.taskPage.preview.blocked': 'Tasks are not submitted in preview mode',
  'component.pageRenderer.taskPage.result.title': 'Task result',
  'component.pageRenderer.taskPage.result.viewMissing': 'Task result view is not configured',
  'component.pageRenderer.taskPage.status.label': 'Status:',
  'component.pageRenderer.taskPage.status.title': 'Task status',
  'component.pageRenderer.taskPage.warning.noCancelBinding':
    'No task cancellation binding configured',
  'component.pageRenderer.taskPage.warning.noStatusBinding':
    'Task submitted, but no status query binding is configured on this page',
  'component.pageRenderer.taskPage.warning.noTaskId': 'No task ID returned',
  'component.pageRenderer.compensationWizard.title': 'Fixed-Step Configuration',
  'component.pageRenderer.compensationWizard.step.basic': 'Task Info',
  'component.pageRenderer.compensationWizard.step.targets': 'Targets & Quantity',
  'component.pageRenderer.compensationWizard.step.review': 'Review & Submit',
  'component.pageRenderer.compensationWizard.field.type': 'Task type',
  'component.pageRenderer.compensationWizard.field.title': 'Title / reason',
  'component.pageRenderer.compensationWizard.field.detail': 'Body / reason',
  'component.pageRenderer.compensationWizard.field.range': 'Delivery range',
  'component.pageRenderer.compensationWizard.field.server': 'Server',
  'component.pageRenderer.compensationWizard.field.player': 'Player ID',
  'component.pageRenderer.compensationWizard.field.amount': 'Per target (gold)',
  'component.pageRenderer.compensationWizard.field.confirm': 'Confirm task submission',
  'component.pageRenderer.compensationWizard.success': 'Task submitted',
  'component.pageRenderer.compensationWizard.approval':
    'Submitted for approval; execution waits for approval',
  'component.pageRenderer.compensationWizard.error': 'Submission failed',
  'component.pageRenderer.compensationWizard.retry': 'Resubmit',
  // GUX-011/012/013 benchmark flow
  'component.pageRenderer.compensationWizard.option.mail': 'Mail',
  'component.pageRenderer.compensationWizard.option.compensation': 'Compensation',
  'component.pageRenderer.compensationWizard.range.all': 'All players',
  'component.pageRenderer.compensationWizard.range.server': 'By server',
  'component.pageRenderer.compensationWizard.range.players': 'By player',
  'component.pageRenderer.compensationWizard.targets.selectedCount': '{count} player(s) selected',
  'component.pageRenderer.compensationWizard.targets.allHint':
    'All players: the final target count is decided by the server',
  'component.pageRenderer.compensationWizard.targets.serverHint':
    'All players on server {server}: the final target count is decided by the server',
  'component.pageRenderer.compensationWizard.summary.title': 'Pre-submit summary',
  'component.pageRenderer.compensationWizard.summary.targets': 'Targets',
  'component.pageRenderer.compensationWizard.summary.perAmount': 'Per target',
  'component.pageRenderer.compensationWizard.summary.total': 'Total',
  'component.pageRenderer.compensationWizard.summary.approvalNote':
    'Compensation tasks enter approval after submission; execution waits for approval',
  'component.pageRenderer.compensationWizard.summary.mailNote':
    'Mail tasks start sending right after submission',
  'component.pageRenderer.compensationWizard.receipt.taskId': 'Task ID',
  'component.pageRenderer.compensationWizard.receipt.approvalId': 'Approval ID',
};
