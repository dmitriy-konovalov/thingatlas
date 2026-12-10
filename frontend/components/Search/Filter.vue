<template>
  <Popover>
    <PopoverTrigger as-child>
      <Button size="sm" variant="outline" class="group/filter">
        {{ label }} {{ len }}
        <MdiChevronDown class="transition-transform group-data-[state=open]/filter:rotate-180" />
      </Button>
    </PopoverTrigger>
    <PopoverContent class="z-40 p-0">
      <div class="p-4 shadow-sm">
        <Input v-model="search" type="text" :placeholder="$t('components.search.filter.search_placeholder')" />
      </div>
      <div class="max-h-72 divide-y overflow-y-auto">
        <Label
          v-for="v in selectedView"
          :key="v.id"
          class="flex cursor-pointer justify-between px-4 py-2 text-sm hover:bg-accent hover:text-accent-foreground"
        >
          <div>
            <span>{{ optionLabel(v) }}</span>
            <span v-if="v.treeString && v.treeString !== v.name" class="ml-auto text-xs">{{ v.treeString }}</span>
          </div>
          <Checkbox :model-value="true" @update:model-value="_ => (selected = selected.filter(s => s.id !== v.id))" />
        </Label>
        <hr v-if="selected.length > 0" />
        <Label
          v-for="v in unselected"
          :key="v.id"
          class="flex cursor-pointer justify-between px-4 py-2 text-sm hover:bg-accent hover:text-accent-foreground"
        >
          <div>
            <div>{{ optionLabel(v) }}</div>
            <div v-if="v.treeString && v.treeString !== v.name" class="ml-auto text-xs">
              {{ v.treeString }}
            </div>
          </div>
          <Checkbox :model-value="false" @update:model-value="_ => (selected = [...selected, v])" />
        </Label>
      </div>
    </PopoverContent>
  </Popover>
</template>

<script setup lang="ts">
  import MdiChevronDown from "~icons/mdi/chevron-down";
  import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
  import { Button } from "@/components/ui/button";
  import { Checkbox } from "@/components/ui/checkbox";
  import { Input } from "@/components/ui/input";
  import { Label } from "@/components/ui/label";

  type Option = {
    name: string;
    id: string;
    treeString?: string;
  };

  type Props = {
    label?: string;
    options: Option[];
    modelValue?: Option[];
    optionLabel?: (option: Option) => string;
  };

  const search = ref("");
  const searchFold = computed(() => search.value.toLowerCase());

  const emit = defineEmits(["update:modelValue"]);
  const props = withDefaults(defineProps<Props>(), {
    label: "",
    modelValue: () => [],
    optionLabel: (option: Option) => option.name,
  });

  const len = computed(() => {
    return selected.value.length > 0 ? `(${selected.value.length})` : "";
  });

  const selected = useVModel(props, "modelValue", emit);

  function matchesSearch(option: Option): boolean {
    return [option.name, props.optionLabel(option)].some(name => name.toLowerCase().includes(searchFold.value));
  }

  const selectedView = computed(() => selected.value.filter(matchesSearch));
  const unselected = computed(() =>
    props.options.filter(option => matchesSearch(option) && selected.value.every(picked => picked.id !== option.id))
  );
</script>
