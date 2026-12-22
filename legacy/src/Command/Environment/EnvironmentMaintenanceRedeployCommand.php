<?php

declare(strict_types=1);

namespace Platformsh\Cli\Command\Environment;

use Platformsh\Cli\Command\CommandBase;
use Platformsh\Cli\Console\Option;
use Platformsh\Cli\Selector\Selector;
use Platformsh\Cli\Selector\SelectorConfig;
use Platformsh\Cli\Service\ActivityLoader;
use Platformsh\Cli\Service\ActivityMonitor;
use Platformsh\Cli\Service\Api;
use Platformsh\Cli\Service\Config;
use Platformsh\Cli\Service\QuestionHelper;
use Platformsh\Client\Model\Activity;
use Symfony\Component\Console\Attribute\AsCommand;
use Symfony\Component\Console\Input\InputInterface;
use Symfony\Component\Console\Input\InputOption;
use Symfony\Component\Console\Output\OutputInterface;

#[AsCommand(name: 'environment:maintenance-redeploy', description: 'Redeploy an environment with the latest image updates', aliases: ['maintenance-redeploy'])]
class EnvironmentMaintenanceRedeployCommand extends CommandBase
{
    private const OPERATION = 'maintenance-redeploy';
    private const ACTIVITY_TYPE = 'environment.maintenance.redeploy';

    public function __construct(private readonly ActivityLoader $activityLoader, private readonly ActivityMonitor $activityMonitor, private readonly Api $api, private readonly Config $config, private readonly QuestionHelper $questionHelper, private readonly Selector $selector)
    {
        parent::__construct();
    }

    protected function configure(): void
    {
        $this->addOption('all', null, InputOption::VALUE_NONE, 'Redeploy all active environments on the project, at intervals. Requires project admin access. Does not wait for completion unless --wait is used.');
        $this->selector->addProjectOption($this->getDefinition());
        $this->selector->addEnvironmentOption($this->getDefinition());
        $this->addCompleter($this->selector);
        $this->activityMonitor->addWaitOptions($this->getDefinition(), 'default, except with --all');
        $this->setHelp(
            <<<EOF
                This applies the latest patch updates (such as security fixes) to the images of apps and services.

                If the project has a maintenance window, a normal redeployment does not apply these updates. Use this command to apply them without waiting for the next window.

                The current deployment is used, even if the last deployment failed: new code is not built, and staged changes are not deployed.

                This can cause brief downtime.
                EOF,
        );
        $this->addExample('Redeploy the environment "main" with the latest image updates', '-e main');
        $this->addExample('Redeploy all active environments on the project', '--all');
    }

    protected function execute(InputInterface $input, OutputInterface $output): int
    {
        $all = Option::bool($input, 'all');
        if ($all && $input->getOption('environment') !== null) {
            $this->stdErr->writeln('The <error>--all</error> and <error>--environment</error> options cannot be used together.');

            return 1;
        }

        $selection = $this->selector->getSelection($input, new SelectorConfig(
            selectEnv: !$all,
            chooseEnvFilter: SelectorConfig::filterEnvsMaybeActive(),
        ));
        $project = $selection->getProject();

        if ($all) {
            $resource = $project;
            if (!$project->operationAvailable(self::OPERATION, true)) {
                $this->stdErr->writeln(sprintf(
                    "Operation not available: The environments on the project %s can't all be redeployed. This requires project admin access.",
                    $this->api->getProjectLabel($project, 'error'),
                ));

                return 1;
            }
            $question = sprintf('Are you sure you want to redeploy <comment>all active environments</comment> on the project %s with the latest image updates?', $this->api->getProjectLabel($project, 'comment'));
        } else {
            $resource = $environment = $selection->getEnvironment();
            if (!$environment->operationAvailable(self::OPERATION, true)) {
                $this->stdErr->writeln(sprintf(
                    "Operation not available: The environment %s can't be redeployed.",
                    $this->api->getEnvironmentLabel($environment, 'error'),
                ));
                if (!$environment->isActive()) {
                    $this->stdErr->writeln('The environment is not active.');
                }

                return 1;
            }
            $question = sprintf('Are you sure you want to redeploy the environment <comment>%s</comment> with the latest image updates?', $environment->id);
        }

        $this->stdErr->writeln('This can cause brief downtime.');
        if (!$this->questionHelper->confirm($question)) {
            return 1;
        }

        $wait = (!$all || Option::bool($input, 'wait')) && $this->activityMonitor->shouldWait($input);

        // If maintenance is already scheduled, the API runs that activity now, but leaves it out of the result.
        $activities = $wait
            ? $this->activityLoader->load($resource, null, [self::ACTIVITY_TYPE], null, ['scheduled', Activity::STATE_PENDING])
            : [];

        // The "safe" flag allows this after a failed deployment, and always upgrades the images.
        $result = $resource->runOperation(self::OPERATION, 'POST', ['safe' => true]);

        if ($wait) {
            if ($all) {
                // Ignore activities that are not started, e.g. on paused environments: the API marks the others as "manual".
                $started = array_filter($activities, function (Activity $activity): bool {
                    $activity->refresh();

                    return !empty($activity->parameters['manual']);
                });
                if ($skipped = count($activities) - count($started)) {
                    $this->stdErr->writeln('');
                    $this->stdErr->writeln(sprintf('Not waiting for already scheduled maintenance that was not started now (activities: %d).', $skipped));
                }
                $activities = $started;
            }

            return $this->activityMonitor->waitMultiple([...$activities, ...$result->getActivities()], $project) ? 0 : 1;
        }

        if ($all) {
            $this->stdErr->writeln('');
            $this->stdErr->writeln('The environments will be redeployed at intervals.');
            $this->stdErr->writeln(sprintf(
                'To check progress, run: <info>%s activity:list --project %s --all --type %s</info>',
                $this->config->getStr('application.executable'),
                $project->id,
                self::ACTIVITY_TYPE,
            ));
        }

        return 0;
    }
}
