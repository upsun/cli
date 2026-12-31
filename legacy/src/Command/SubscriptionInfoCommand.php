<?php

declare(strict_types=1);

namespace Platformsh\Cli\Command;

use GuzzleHttp\Exception\RequestException;
use GuzzleHttp\Utils;
use Platformsh\Cli\Console\Argument;
use Platformsh\Cli\Console\Option;
use Platformsh\Cli\Selector\Selector;
use Platformsh\Cli\Service\Api;
use Platformsh\Cli\Service\Config;
use Platformsh\Cli\Service\QuestionHelper;
use Platformsh\Cli\Console\AdaptiveTableCell;
use Platformsh\Cli\Service\PropertyFormatter;
use Platformsh\Cli\Service\Table;
use Platformsh\Client\Model\ApiResourceBase;
use Platformsh\Client\Model\Organization\Project as OrgProject;
use Platformsh\Client\Model\Project;
use Platformsh\Client\Model\Region;
use Platformsh\Client\Model\Subscription;
use Symfony\Component\Console\Attribute\AsCommand;
use Symfony\Component\Console\Input\InputArgument;
use Symfony\Component\Console\Input\InputInterface;
use Symfony\Component\Console\Input\InputOption;
use Symfony\Component\Console\Output\OutputInterface;

#[AsCommand(name: 'subscription:info', description: 'Read or modify subscription properties')]
class SubscriptionInfoCommand extends CommandBase
{
    /** The writable properties, and their types. */
    private const WRITABLE = ['plan' => 'string', 'environments' => 'int', 'storage' => 'int'];

    /** Project properties in the Projects API, and their names in this command. */
    private const RENAMED = [
        'id' => 'project_id',
        'subscription_id' => 'id',
        'title' => 'project_title',
        'region' => 'project_region',
        'trial_plan' => 'is_trial_plan',
        'dedicated_tag' => 'enterprise_tag',
        'cse_notes' => 'project_notes',
    ];

    /** Properties which are project add-ons with a SKU. */
    private const SKU_ADDONS = [
        'backups',
        'big_dev',
        'big_dev_service',
        'blackfire',
        'continuous_profiling',
        'project_support_level',
        'observability_suite',
    ];

    /** Properties which are project add-ons with a quantity. */
    private const QUANTITY_ADDONS = ['environments', 'storage', 'user_licenses'];

    /** Properties read from the project's region. */
    private const REGION_PROPERTIES = ['green', 'project_endpoint', 'project_region_label'];

    /** Properties of the subscriptions API that the Projects API does not provide. */
    private const UNAVAILABLE = ['invoiced', 'services'];

    public function __construct(private readonly Api $api, private readonly Config $config, private readonly PropertyFormatter $propertyFormatter, private readonly QuestionHelper $questionHelper, private readonly Selector $selector, private readonly Table $table)
    {
        parent::__construct();
    }

    protected function configure(): void
    {
        $this
            ->addArgument('property', InputArgument::OPTIONAL, 'The name of the property')
            ->addArgument('value', InputArgument::OPTIONAL, 'Set a new value for the property')
            ->addOption('id', 's', InputOption::VALUE_REQUIRED, 'The subscription ID');
        PropertyFormatter::configureInput($this->getDefinition());
        Table::configureInput($this->getDefinition());
        $this->selector->addProjectOption($this->getDefinition());
        $this->addCompleter($this->selector);
        $this->addExample('View all subscription properties')
             ->addExample('View the subscription status', 'status')
             ->addExample('View the storage limit (in MiB)', 'storage');
    }

    protected function execute(InputInterface $input, OutputInterface $output): int
    {
        $id = Option::stringOrNull($input, 'id');
        $property = Argument::stringOrNull($input, 'property');
        $project = null;
        if (empty($id)) {
            $selection = $this->selector->getSelection($input);
            $project = $selection->getProject();
        }

        $resource = false;
        if (!$this->config->getBool('api.organizations')) {
            $id = $project ? (string) $project->getSubscriptionId() : (string) $id;
            $resource = $this->api->loadSubscription($id, $project);
        } else {
            $topLevelProperty = $property !== null ? explode('.', $property)[0] : null;
            if (in_array($topLevelProperty, self::UNAVAILABLE, true)) {
                $this->stdErr->writeln("The property is no longer available: <error>$property</error>");
                return 1;
            }
            $project = $project ?: $this->findProject((string) $id);
            if ($project) {
                $resource = $this->loadFromProjectsApi($project, $topLevelProperty);
                if (!$resource) {
                    $this->stdErr->writeln(sprintf('Project not found: <error>%s</error>', $project->id));
                    return 1;
                }
            }
        }
        if (!$resource) {
            $this->stdErr->writeln(sprintf('Subscription not found: <error>%s</error>', $id));

            return 1;
        }

        if (!$property) {
            return $this->listProperties($resource);
        }

        $value = Argument::stringOrNull($input, 'value');
        if ($value !== null) {
            return $this->setProperty($property, $value, $resource, $project ?: null);
        }

        $value = match ($property) {
            'url' => $this->getUrl($resource),
            default => $this->api->getNestedProperty($resource, $property),
        };

        $output->writeln($this->propertyFormatter->format($value, $property), OutputInterface::OUTPUT_RAW);

        return 0;
    }

    /**
     * Finds a project by its subscription ID.
     */
    private function findProject(string $subscriptionId): Project|false
    {
        foreach ($this->api->getMyProjects() as $info) {
            if ($info->subscription_id === $subscriptionId) {
                return $this->api->getProject($info->id);
            }
        }
        return false;
    }

    /**
     * Loads a project from the Projects API, with the property names of the subscriptions API.
     *
     * @param string|null $property The top-level property needed, or null for all of them.
     */
    private function loadFromProjectsApi(Project $project, ?string $property): OrgProject|false
    {
        $orgProject = OrgProject::get($project->id, $this->api->getOrgProjectsUrl($project), $this->api->getHttpClient());
        if (!$orgProject) {
            return false;
        }

        $values = [];
        foreach ($orgProject->getData() as $key => $value) {
            $values[self::RENAMED[$key] ?? $key] = $value;
        }
        if (isset($values['organization_id'])) {
            $values['owner'] = $values['organization_id'];
            $values['owner_info'] = ['type' => 'organization'];
        }
        if (($values['status'] ?? null) === 'failed') {
            $values['status'] = Subscription::STATUS_FAILED;
        }

        $addonProperties = [...self::QUANTITY_ADDONS, ...self::SKU_ADDONS, 'environment_options', 'hipaa'];
        if ($property === null || in_array($property, $addonProperties, true)) {
            try {
                $addons = $this->getAddons($project);
            } catch (RequestException $e) {
                // List the other properties if the add-ons are not accessible.
                if ($property !== null || !in_array($e->getResponse()?->getStatusCode(), [403, 404], true)) {
                    throw $e;
                }
                $this->stdErr->writeln('<comment>Warning:</comment> the properties that depend on add-ons could not be loaded.');
                $addons = null;
            }
            if ($addons !== null) {
                $values = array_merge($values, $this->getAddonValues($project, $addons, $property));
            }
        }
        $regionId = $values['project_region'] ?? null;
        if (is_string($regionId) && $regionId !== '' && ($property === null || in_array($property, self::REGION_PROPERTIES, true))) {
            $values = array_merge($values, $this->getRegionValues($regionId, $project->id));
        }

        return new OrgProject($values, $orgProject->getUri(), $this->api->getHttpClient());
    }

    /**
     * Returns a project's add-ons, by type, except failed ones, which have no effect.
     *
     * @return array<string, array{id: string, type: string, status: string, sku?: string, quantity?: int, plan_options?: array<string, int[]>}>
     */
    private function getAddons(Project $project): array
    {
        $response = $this->api->getHttpClient()->request('GET', $this->getAddonsUrl($project));
        /** @var array{items?: list<array{id: string, type: string, status: string, sku?: string, quantity?: int, plan_options?: array<string, int[]>}>} $data */
        $data = (array) Utils::jsonDecode((string) $response->getBody(), true);
        $addons = array_filter($data['items'] ?? [], fn(array $addon): bool => $addon['status'] !== 'failed');

        return array_column($addons, null, 'type');
    }

    private function getAddonsUrl(Project $project): string
    {
        return $this->api->getOrgProjectsUrl($project) . '/' . rawurlencode($project->id) . '/addons';
    }

    /**
     * Returns the properties that depend on the project's add-ons.
     *
     * @param array<string, array{sku?: string, quantity?: int, plan_options?: array<string, int[]>}> $addons
     * @param string|null $property The top-level property needed, or null for all of them.
     *
     * @return array<string, mixed>
     */
    private function getAddonValues(Project $project, array $addons, ?string $property): array
    {
        $values = [];
        foreach (self::SKU_ADDONS as $type) {
            $values[$type] = $addons[$type]['sku'] ?? null;
        }
        $values['hipaa'] = !empty($addons['hipaa']['sku']);
        if (isset($addons['environments']['plan_options'])) {
            $values['environment_options'] = $addons['environments']['plan_options'];
        }

        // Without an add-on, the project has the plan's allowance. The cached project may have a previous plan.
        $needed = $property === null ? self::QUANTITY_ADDONS : array_intersect(self::QUANTITY_ADDONS, [$property]);
        if (array_diff($needed, array_keys($addons))) {
            $project->refresh();
        }
        /** @var array{environments?: int, storage?: int, user_licenses?: int, resources?: array{development?: array{max_environments?: ?int}}} $allowance */
        $allowance = $project->getProperty('subscription', false) ?: [];
        $allowance['environments'] ??= $allowance['resources']['development']['max_environments'] ?? null;
        foreach (self::QUANTITY_ADDONS as $type) {
            $values[$type] = $addons[$type]['quantity'] ?? $allowance[$type] ?? null;
        }

        return $values;
    }

    /**
     * Returns the properties that depend on the project's region, if the user can view it.
     *
     * @return array<string, mixed>
     */
    private function getRegionValues(string $regionId, string $projectId): array
    {
        try {
            $region = Region::get($regionId, '/regions', $this->api->getHttpClient());
        } catch (RequestException $e) {
            if (!in_array($e->getResponse()?->getStatusCode(), [403, 404], true)) {
                throw $e;
            }
            $region = false;
        }
        if (!$region) {
            return [];
        }
        /** @var array{label?: string, endpoint?: string, environmental_impact?: array{green?: bool}} $data */
        $data = $region->getData();
        $values = ['green' => $data['environmental_impact']['green'] ?? false];
        if (isset($data['label'])) {
            $values['project_region_label'] = $data['label'];
        }
        if (isset($data['endpoint'])) {
            $values['project_endpoint'] = $data['endpoint'] . '/projects/' . $projectId;
        }

        return $values;
    }

    private function getUrl(ApiResourceBase $resource): string
    {
        if ($resource instanceof OrgProject) {
            return rtrim($this->config->getApiUrl(), '/') . $resource->getUri(false);
        }

        return $resource->getUri(true);
    }

    protected function listProperties(ApiResourceBase $resource): int
    {
        $headings = [];
        $values = [];
        foreach ($resource->getProperties() as $key => $value) {
            $headings[] = new AdaptiveTableCell($key, ['wrap' => false]);
            $values[] = $this->propertyFormatter->format($value, $key);
        }
        $this->table->renderSimple($values, $headings);

        return 0;
    }

    protected function setProperty(string $property, string $value, ApiResourceBase $resource, ?Project $project): int
    {
        $type = $this->getType($property);
        if (!$type) {
            $this->stdErr->writeln("Property not writable: <error>$property</error>");
            return 1;
        }
        if ($type === 'int') {
            $value = (int) $value;
        }
        $currentValue = $resource->getProperty($property, false);
        if ($currentValue === $value) {
            $this->stdErr->writeln(
                "Property <info>$property</info> already set as: " . $this->propertyFormatter->format($value, $property),
            );

            return 0;
        }
        $confirmMessage = sprintf(
            "Are you sure you want to change property '%s' from <comment>%s</comment> to <comment>%s</comment>?",
            $property,
            $this->propertyFormatter->format($currentValue, $property),
            $this->propertyFormatter->format($value, $property),
        );
        if ($this->config->getBool('warnings.project_users_billing')) {
            $warning = sprintf(
                '<comment>This action may %s the cost of your subscription.</comment>',
                is_numeric($value) && $value > $currentValue ? 'increase' : 'change',
            );
            $confirmMessage = $warning . "\n" . $confirmMessage;
            if (!$this->questionHelper->confirm($confirmMessage)) {
                return 1;
            }
        }

        if ($resource instanceof Subscription) {
            $resource->update([$property => $value]);
        } elseif ($project !== null) {
            $this->updateProject($project, $property, $value);
        }
        $this->stdErr->writeln(sprintf(
            'Property <info>%s</info> set to: %s',
            $property,
            $this->propertyFormatter->format($value, $property),
        ));

        return 0;
    }

    /**
     * Updates a project's plan or an add-on, through the Projects API.
     */
    private function updateProject(Project $project, string $property, string|int $value): void
    {
        $client = $this->api->getHttpClient();
        if ($property === 'plan') {
            $url = $this->api->getOrgProjectsUrl($project) . '/' . rawurlencode($project->id);
            $client->request('PATCH', $url, ['json' => ['plan' => $value]]);
            return;
        }

        $url = $this->getAddonsUrl($project);
        $addon = $this->getAddons($project)[$property] ?? null;
        if ($addon === null) {
            $client->request('POST', $url, ['json' => ['type' => $property, 'quantity' => $value]]);
        } else {
            $client->request('PATCH', $url . '/' . rawurlencode($addon['id']), ['json' => ['quantity' => $value]]);
        }
    }

    /**
     * Get the type of a writable property.
     */
    protected function getType(string $property): string|false
    {
        return self::WRITABLE[$property] ?? false;
    }
}
